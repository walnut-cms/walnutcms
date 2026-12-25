package systemupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/walnut-cms/walnutcms/internal/releaseversion"
	"gorm.io/gorm"
	"os"
	"path/filepath"
)

// ensureCurrentReleaseRecorded adds the running release to this database's
// release history when no controller transition has recorded it yet, such as
// on a fresh installation. Only planning calls it; listing never writes.
func (a *Agent) ensureCurrentReleaseRecorded(ctx context.Context, db *gorm.DB) error {
	if _, found, err := installedRelease(db, a.config.CurrentVersion); err != nil || found {
		return err
	}
	identity, err := a.deploymentIdentity(ctx)
	if err != nil {
		return err
	}
	manifest, bundle, compatibility, err := a.fetchSignedRelease(ctx, identity.Version)
	if err != nil {
		return err
	}
	if identity.Commit != bundle.SourceBuildCommit {
		return errors.New("running release differs from its signed release metadata")
	}
	return a.recordInstalledRelease(db, TransitionRecord{ManifestBody: manifest.SignedBody, Signature: manifest.SignatureBase64, CompatibilityBody: compatibility}, bundle)
}

func (a *Agent) checkReleasePolicy(ctx context.Context, manifest Manifest, commit string) error {
	if manifest.ControllerProtocol > 1 {
		return errors.New("target release requires a newer independent release controller")
	}
	installed := a.channel()
	// Every execution checks the currently signed security policy. Cached signed
	// revocations accumulate, so an older pointer cannot undo a revocation.
	if err := a.cacheSecurityPolicy(ctx, releaseversion.ChannelStable); err != nil {
		// Before the first stable release only the beta channel exists.
		if installed != releaseversion.ChannelBeta || !errors.Is(err, errNotPublished) {
			return err
		}
	}
	// Either channel can revoke builds before the other does, so running or
	// installing a beta consults both.
	if installed == releaseversion.ChannelBeta || releaseversion.Channel(manifest.Version) == releaseversion.ChannelBeta {
		if err := a.cacheSecurityPolicy(ctx, releaseversion.ChannelBeta); err != nil {
			return err
		}
	}
	_, err := a.checkCachedRevocations(manifest, commit)
	return err
}

// cacheSecurityPolicy stores the signed revocations of a channel's newest release.
func (a *Agent) cacheSecurityPolicy(ctx context.Context, channel string) error {
	latest, err := a.fetcher.Fetch(ctx, channel)
	if err != nil {
		return fmt.Errorf("verify current release revocations: %w", err)
	}
	path := filepath.Join(a.config.StateDir, "security-policies")
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	// Preserve exact signed bytes, not the decoded/reencoded manifest.
	envelope, _ := json.Marshal(struct {
		Body      []byte
		Signature string
	}{latest.SignedBody, latest.SignatureBase64})
	digest := sha256.Sum256(latest.SignedBody)
	return writePrivateState(filepath.Join(path, latest.Version+"-"+hex.EncodeToString(digest[:])+".json"), envelope)
}

// checkOfflineReleasePolicy applies checkReleasePolicy while the publication
// service is unreachable: only revocations cached by earlier checks are known.
// It returns how many cached signed policies were consulted.
func (a *Agent) checkOfflineReleasePolicy(manifest Manifest, commit string) (int, error) {
	if manifest.ControllerProtocol > 1 {
		return 0, errors.New("target release requires a newer independent release controller")
	}
	return a.checkCachedRevocations(manifest, commit)
}

func (a *Agent) checkCachedRevocations(manifest Manifest, commit string) (int, error) {
	entries, err := os.ReadDir(filepath.Join(a.config.StateDir, "security-policies"))
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		encoded, err := os.ReadFile(filepath.Join(a.config.StateDir, "security-policies", entry.Name()))
		if err != nil {
			return checked, err
		}
		var proof struct {
			Body      []byte
			Signature string
		}
		if json.Unmarshal(encoded, &proof) != nil {
			return checked, errors.New("cached security policy is invalid")
		}
		policy, err := a.fetcher.verifySignedPolicy(proof.Body, proof.Signature)
		if err != nil {
			return checked, err
		}
		checked++
		for _, revocation := range policy.RevokedBuilds {
			if revocation.Version == manifest.Version && (revocation.BuildCommit == "" || revocation.BuildCommit == commit) {
				return checked, fmt.Errorf("release revoked: %s", revocation.Reason)
			}
		}
	}
	return checked, nil
}

func (a *Agent) checkRecoveryCapacity(ctx context.Context, db *gorm.DB) error {
	var size int64
	if err := db.WithContext(ctx).Raw("SELECT pg_database_size(current_database())").Scan(&size).Error; err != nil {
		return err
	}
	// Local media goes to the media repository, which is on this host with
	// local recovery storage. Files on S3 or R2 are not copied.
	assets, err := recoveryLocalMediaBytes(ctx, db)
	if err != nil {
		return err
	}
	// Dump, extracted verification and encrypted archive coexist. Object bytes
	// and OCI images need headroom beyond the database. The actual write remains
	// fail-closed if compression/retained plugins exceed this estimate.
	return requireRecoverySpace(a.config.StateDir, uint64(size+assets)*3+2<<30)
}

func (f ManifestFetcher) verifySignedPolicy(body []byte, signature string) (Manifest, error) {
	raw, err := base64.StdEncoding.DecodeString(signature)
	if err != nil || len(f.PublicKey) != ed25519.PublicKeySize || !ed25519.Verify(f.PublicKey, body, raw) {
		return Manifest{}, errors.New("cached security policy signature is invalid")
	}
	var manifest Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return manifest, err
	}
	return manifest, nil
}

func checkTargetDependencies(db *gorm.DB, manifest Manifest, source string) error {
	if manifest.MinimumSourceVersion != "" {
		comparison, err := releaseversion.Compare(source, manifest.MinimumSourceVersion)
		if err != nil || comparison < 0 {
			return fmt.Errorf("install the signed bridge release %s before this target", manifest.MinimumSourceVersion)
		}
	}
	return checkPostgresBounds(db, manifest)
}

// checkPostgresBounds rejects a release whose signed PostgreSQL range excludes
// the server behind db.
func checkPostgresBounds(db *gorm.DB, manifest Manifest) error {
	var version int
	if err := db.Raw("SELECT current_setting('server_version_num')::integer / 10000").Scan(&version).Error; err != nil {
		return err
	}
	if (manifest.MinimumPostgresMajor > 0 && version < manifest.MinimumPostgresMajor) || (manifest.MaximumPostgresMajor > 0 && version > manifest.MaximumPostgresMajor) {
		return errors.New("target release does not support the installed PostgreSQL major version")
	}
	return nil
}
