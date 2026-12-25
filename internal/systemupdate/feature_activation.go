package systemupdate

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/internal/releaseversion"
	"gorm.io/gorm"
)

type ActivationChoice struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
}

// currentReleaseMetadata reads the running release's recorded metadata, or
// fetches its signed metadata without recording it.
func (a *Agent) currentReleaseMetadata(ctx context.Context, db *gorm.DB) (releasecompat.Bundle, error) {
	if bundle, found, err := installedRelease(db, a.config.CurrentVersion); err != nil || found {
		return bundle, err
	}
	_, bundle, _, err := a.fetchSignedRelease(ctx, a.config.CurrentVersion)
	return bundle, err
}

func (a *Agent) activationChoices(ctx context.Context) ([]ActivationChoice, error) {
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return nil, err
	}
	defer closeDB()
	bundle, err := a.currentReleaseMetadata(ctx, db)
	if err != nil {
		return nil, err
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return nil, err
	}
	choices := []ActivationChoice{}
	for _, feature := range bundle.FeatureActivations {
		choices = append(choices, ActivationChoice{ID: feature.ID, Description: feature.Description, Active: releasecompat.Covers([]string{feature.ID}, state.ActiveFeatures)})
	}
	return choices, nil
}

func (a *Agent) prepareActivationPlan(ctx context.Context, featureID, actor string) (RollbackPlan, error) {
	plan, err := a.prepareUpgradePlan(ctx, a.config.CurrentVersion, actor)
	if err != nil {
		return plan, err
	}
	db, closeDB, err := a.openApplicationDatabase()
	if err != nil {
		return plan, err
	}
	defer closeDB()
	bundle, found, err := installedRelease(db, a.config.CurrentVersion)
	if err != nil {
		return plan, err
	}
	if !found || bundle.SourceBuildCommit != plan.SourceCommit {
		return plan, errors.New("feature activation requires the running release's signed metadata")
	}
	var selected *releasecompat.FeatureActivation
	for i := range bundle.FeatureActivations {
		if bundle.FeatureActivations[i].ID == featureID {
			selected = &bundle.FeatureActivations[i]
		}
	}
	if selected == nil {
		return plan, errors.New("feature has no signed activation contract")
	}
	var state models.SchemaCompatibilityState
	if err := db.First(&state, "id = 'global'").Error; err != nil {
		return plan, err
	}
	if releasecompat.Covers([]string{featureID}, state.ActiveFeatures) {
		return plan, errors.New("feature is already active")
	}
	// Older installed releases that cannot read or tolerate the activated
	// format stop being rollback targets.
	releases, err := installedReleases(db)
	if err != nil {
		return plan, err
	}
	for _, release := range releases {
		if comparison, err := releaseversion.Compare(release.SourceVersion, a.config.CurrentVersion); err != nil || comparison >= 0 {
			continue
		}
		if !releasecompat.Covers(selected.RequiredReaders, release.ReadableDataCapabilities) || !releasecompat.Covers(selected.RequiredWriters, release.WritableDataCapabilities) || !releasecompat.Covers([]string{featureID}, release.AllowedFeatures) {
			plan.RemovedTargets = append(plan.RemovedTargets, release.SourceVersion)
		}
	}
	plan.Action = "activate"
	plan.Feature = featureID
	plan.Digest = rollbackPlanDigest(plan)
	return plan, nil
}

func activateFeature(db *gorm.DB, plan RollbackPlan, bundle releasecompat.Bundle) error {
	var feature *releasecompat.FeatureActivation
	for i := range bundle.FeatureActivations {
		if bundle.FeatureActivations[i].ID == plan.Feature {
			feature = &bundle.FeatureActivations[i]
		}
	}
	if feature == nil {
		return errors.New("signed feature activation definition is missing")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
			return err
		}
		var state models.SchemaCompatibilityState
		if err := tx.Raw("SELECT * FROM schema_compatibility_states WHERE id = 'global' FOR UPDATE").Scan(&state).Error; err != nil {
			return err
		}
		if state.TimelineID.String() != plan.TimelineID || state.DatabaseID.String() != plan.DatabaseID {
			return errors.New("feature activation timeline changed")
		}
		if state.Generation == plan.Generation+1 && releasecompat.Covers([]string{feature.ID}, state.ActiveFeatures) {
			return nil
		}
		if state.Generation != plan.Generation {
			return errors.New("feature activation generation changed")
		}
		state.ActiveFeatures = unionCapabilities(state.ActiveFeatures, []string{feature.ID})
		state.RequiredReaderCapabilities = unionCapabilities(state.RequiredReaderCapabilities, feature.RequiredReaders)
		state.RequiredWriterCapabilities = unionCapabilities(state.RequiredWriterCapabilities, feature.RequiredWriters)
		state.Generation++
		state.UpdatedAt = time.Now().UTC()
		return tx.Save(&state).Error
	})
}

func unionCapabilities(a, b []string) models.JSONStringSlice {
	set := map[string]bool{}
	for _, value := range append(append([]string{}, a...), b...) {
		set[value] = true
	}
	result := make(models.JSONStringSlice, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
