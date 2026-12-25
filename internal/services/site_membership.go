package services

import (
	"errors"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// ErrSingleSiteLimit means restrict_users_to_single_site forbids the change
// because it would leave a person without an admin role in more than one site.
var ErrSingleSiteLimit = errors.New("person without an admin role can belong to only one site")

// The checks below enforce restrict_users_to_single_site. Callers must hold a
// row lock on the user inside tx so concurrent membership and role writes for
// that user are checked one at a time. Memberships that already exceeded the
// limit when the setting was turned on are kept; only changes that add a site,
// or remove the admin exemption, are rejected.

// AssertSiteMembershipAddAllowed checks adding the user, whose global role is
// role, to siteID.
func AssertSiteMembershipAddAllowed(tx *gorm.DB, userID string, role string, siteID string) error {
	if roleSpansSites(role) {
		return nil
	}
	return assertSiteCountWithinLimit(tx, userID, siteID)
}

// AssertRoleChangeAllowedBySiteLimit checks changing the user's global role
// from previousRole to role.
func AssertRoleChangeAllowedBySiteLimit(tx *gorm.DB, userID string, previousRole string, role string) error {
	if !roleSpansSites(previousRole) || roleSpansSites(role) {
		return nil
	}
	return assertSiteCountWithinLimit(tx, userID, "")
}

// roleSpansSites reports whether a global role is exempt from the limit.
func roleSpansSites(role string) bool {
	return role == string(models.RoleAdmin) || role == string(models.RoleSuperAdmin)
}

// assertSiteCountWithinLimit reads the setting through tx, not the settings
// cache: the cache could be stale on this replica, and refreshing it would
// need a second pool connection while tx holds one.
func assertSiteCountWithinLimit(tx *gorm.DB, userID string, addingSiteID string) error {
	restricted, err := readBoolSetting(tx, settingRestrictUsersToSingleSite, false)
	if err != nil || !restricted {
		return err
	}
	var siteIDs []string
	if err := tx.Model(&models.UserSite{}).Where("user_id = ?", userID).Pluck("site_id", &siteIDs).Error; err != nil {
		return err
	}
	sites := make(map[string]struct{}, len(siteIDs)+1)
	for _, siteID := range siteIDs {
		sites[siteID] = struct{}{}
	}
	if addingSiteID != "" {
		sites[addingSiteID] = struct{}{}
	}
	if len(sites) > 1 {
		return ErrSingleSiteLimit
	}
	return nil
}
