package systemupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
)

// Restores must stay possible while the release publication service or the
// container registry is down. Every release a recovery point can return to is
// archived with it, and every installed release is recorded with its signed
// bytes, so these fallbacks re-verify those copies with the pinned key instead
// of trusting the network. Only an outage triggers them: content that fails
// verification is never accepted, and a revoked release is never installed.

// archivedRelease reads the signed release files kept in a verified recovery
// archive.
type archivedRelease struct {
	point RecoveryPoint
	path  string
	key   []byte
}

func (a *Agent) openArchivedRelease(recoveryID string) (*archivedRelease, error) {
	point, path, key, err := a.loadVerifiedRecoveryPoint(recoveryID)
	if err != nil {
		return nil, err
	}
	return &archivedRelease{point: point, path: path, key: key}, nil
}

func (r *archivedRelease) read(name string, limit int64) ([]byte, error) {
	if file, found := archivedRecoveryFile(r.point, name); found && file.Size > limit {
		return nil, fmt.Errorf("archived %s exceeds the allowed size", name)
	}
	var body bytes.Buffer
	if err := copyArchivedRecoveryFile(r.point, r.path, r.key, name, &body); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// extract writes an archived file to destination through a temporary file,
// so a partial copy is never mistaken for a verified one.
func (r *archivedRelease) extract(name, destination string, perm os.FileMode) error {
	temporary := destination + ".extracting"
	if err := os.Remove(temporary); err != nil && !os.IsNotExist(err) {
		return err
	}
	output, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	copyErr := copyArchivedRecoveryFile(r.point, r.path, r.key, name, output)
	if err := errors.Join(copyErr, output.Sync(), output.Close()); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return os.Rename(temporary, destination)
}

// stageArtifact is stageArtifact for a signed release artifact kept in the
// archive; the staged copy must still match the signed manifest.
func (r *archivedRelease) stageArtifact(root string, artifact Artifact) (string, error) {
	path := filepath.Join(root, artifact.Filename)
	if !fileIsRegular(path) {
		if err := r.extract("artifacts/"+artifact.Filename, path, 0600); err != nil {
			return "", fmt.Errorf("%w; the recovery point was created without this release artifact", err)
		}
	}
	actual, err := inspectRecoveryFile(root, path)
	if err != nil || actual.SHA256 != artifact.SHA256 || actual.Size != artifact.Size {
		return "", errors.New("archived release artifact differs from the signed release")
	}
	return path, nil
}

func (a *Agent) archivedReleaseBundle(r *archivedRelease, version string) (Manifest, releasecompat.Bundle, []byte, error) {
	body, err := r.read("artifacts/update.json", MaxManifestBytes)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	signature, err := r.read("artifacts/update.json.sig", 4096)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	manifest, err := a.fetcher.verifySignedManifest(body, signature, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	artifact, found := manifest.Artifacts["compatibility"]
	if !found {
		return Manifest{}, releasecompat.Bundle{}, nil, errors.New("archived release has no compatibility artifact")
	}
	compatibility, err := r.read("artifacts/"+artifact.Filename, 1<<20)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	bundle, err := a.verifyReleaseBundle(manifest, compatibility, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	return manifest, bundle, compatibility, nil
}

// installedReleaseBundle authenticates a release recorded on db by an earlier
// verified transition.
func (a *Agent) installedReleaseBundle(db *gorm.DB, version string) (Manifest, releasecompat.Bundle, []byte, error) {
	var record models.TrustedReleaseManifest
	if err := db.First(&record, "release_version = ?", version).Error; err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, fmt.Errorf("release %s is not in the installed release history: %w", version, err)
	}
	manifest, err := a.fetcher.verifySignedManifest([]byte(record.ManifestBody), []byte(record.ManifestSignature), version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	compatibility := []byte(record.CompatibilityBody)
	bundle, err := a.verifyReleaseBundle(manifest, compatibility, version)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, err
	}
	return manifest, bundle, compatibility, nil
}

// restoreReleaseBundle resolves a restore target's signed release. When the
// publication service is unreachable it uses the copy archived with the
// recovery point and returns that archive for staging.
func (a *Agent) restoreReleaseBundle(ctx context.Context, recoveryID, version string) (Manifest, releasecompat.Bundle, []byte, *archivedRelease, string, error) {
	manifest, bundle, compatibility, err := a.fetchReleaseBundle(ctx, version)
	if !errors.Is(err, errReleaseSourceUnavailable) {
		return manifest, bundle, compatibility, nil, "", err
	}
	archive, archiveErr := a.openArchivedRelease(recoveryID)
	if archiveErr == nil {
		manifest, bundle, compatibility, archiveErr = a.archivedReleaseBundle(archive, version)
	}
	if archiveErr != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, nil, "", fmt.Errorf("%w; recovery archive fallback failed: %v", err, archiveErr)
	}
	policies, err := a.checkOfflineReleasePolicy(manifest, bundle.SourceBuildCommit)
	if err != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, nil, "", err
	}
	warning := fmt.Sprintf("Release service unreachable: using the recovery archive copy of signed release %s, checked against %d cached revocation policies only", version, policies)
	slog.Warn(warning)
	return manifest, bundle, compatibility, archive, warning, nil
}

// runningReleaseBundle resolves the signed release that is running now, using
// its record on db when the publication service is unreachable. Revocations do
// not apply to it: see fetchSignedRelease.
func (a *Agent) runningReleaseBundle(ctx context.Context, db *gorm.DB, version string) (Manifest, releasecompat.Bundle, []byte, string, error) {
	manifest, bundle, compatibility, err := a.fetchSignedRelease(ctx, version)
	if !errors.Is(err, errReleaseSourceUnavailable) {
		return manifest, bundle, compatibility, "", err
	}
	manifest, bundle, compatibility, localErr := a.installedReleaseBundle(db, version)
	if localErr != nil {
		return Manifest{}, releasecompat.Bundle{}, nil, "", fmt.Errorf("%w; installed release history fallback failed: %v", err, localErr)
	}
	warning := fmt.Sprintf("Release service unreachable: using the installed release history copy of signed release %s", version)
	slog.Warn(warning)
	return manifest, bundle, compatibility, warning, nil
}
