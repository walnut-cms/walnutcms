package services

import (
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// viewFormsPermission is what a team member needs to receive form responses
// by email, as they do to read them in the dashboard. It must match
// middleware.PermViewForms, which this package cannot import.
const viewFormsPermission = "forms:view"

// formEmailMember is a team member who may receive a site's form responses.
type formEmailMember struct {
	models.User
	SiteRole string
}

// formEmailMembers returns the people who can sign in and read the site's
// forms: super admins, and members whose role on the site allows it. With
// targets, it returns only the ones they name.
func formEmailMembers(db *gorm.DB, siteID string, targets []FormEmailTarget) ([]formEmailMember, error) {
	members := db.Table("users").
		Select(`users.id, users.email, users.name, users.role, users.is_active, users.is_verified, users.is_approved, users.ui_locale,
			CASE WHEN users.role = ? THEN users.role ELSE user_sites.role END AS site_role`, models.RoleSuperAdmin).
		Joins("LEFT JOIN user_sites ON user_sites.user_id = users.id AND user_sites.site_id = ?", siteID).
		Where(`users.role = ? OR EXISTS (
			SELECT 1 FROM roles JOIN role_permissions ON role_permissions.role_id = roles.id
			WHERE roles.key = user_sites.role AND role_permissions.permission = ?)`, models.RoleSuperAdmin, viewFormsPermission)

	query := db.Table("(?) AS members", members)
	if targets != nil {
		roles, users := []string{}, []string{}
		for _, target := range targets {
			switch target.Type {
			case FormEmailTargetRole:
				roles = append(roles, target.Value)
			case FormEmailTargetUser:
				users = append(users, target.Value)
			}
		}
		if len(roles)+len(users) == 0 {
			return nil, nil
		}
		query = query.Where("site_role IN ? OR id IN ?", roles, users)
	}
	var found []formEmailMember
	if err := query.Order("name, email").Scan(&found).Error; err != nil {
		return nil, err
	}
	policy, err := ReadAccountAccessPolicy(db)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(found, func(member formEmailMember) bool {
		return policy.Check(&member.User) != AccountAccessAllowed
	}), nil
}

// emailEnvelope holds a message's resolved addresses.
type emailEnvelope struct {
	To, Cc, Bcc []string
}

// resolveFormRecipients turns the configured recipients into addresses. Each
// address is used once, in the most visible field that names it. The locale
// is the first To member's dashboard language.
func resolveFormRecipients(db *gorm.DB, siteID string, notify *FormEmailNotify) (emailEnvelope, string, error) {
	envelope, locale := emailEnvelope{}, models.DefaultLocaleCode
	members, err := formEmailMembers(db, siteID, slices.Concat([]FormEmailTarget{}, notify.To, notify.Cc, notify.Bcc))
	if err != nil {
		return envelope, "", err
	}
	seen := map[string]bool{}
	resolve := func(targets []FormEmailTarget) []string {
		var addresses []string
		add := func(address string) {
			if key := strings.ToLower(address); !seen[key] {
				seen[key] = true
				addresses = append(addresses, address)
			}
		}
		for _, target := range targets {
			if target.Type == FormEmailTargetAddress {
				add(target.Value)
				continue
			}
			for _, member := range members {
				if (target.Type == FormEmailTargetRole && member.SiteRole == target.Value) ||
					(target.Type == FormEmailTargetUser && member.ID == target.Value) {
					if len(seen) == 0 {
						locale = member.UILocale
					}
					add(member.Email)
				}
			}
		}
		return addresses
	}
	envelope.To = resolve(notify.To)
	envelope.Cc = resolve(notify.Cc)
	envelope.Bcc = resolve(notify.Bcc)
	return envelope, locale, nil
}

// maxEmailRecipients is the most addresses Amazon SES and Resend accept on
// one message.
const maxEmailRecipients = 50

// messages splits the envelope into ones a provider accepts. Every message
// needs a To address: when none is left, CC moves up, and people in BCC get a
// message of their own so they never see each other.
func (e emailEnvelope) messages() []emailEnvelope {
	var result []emailEnvelope
	for len(e.To)+len(e.Cc)+len(e.Bcc) > 0 {
		var part emailEnvelope
		room := maxEmailRecipients
		take := func(list *[]string) []string {
			count := min(room, len(*list))
			taken := (*list)[:count:count]
			*list = (*list)[count:]
			room -= count
			return taken
		}
		part.To, part.Cc, part.Bcc = take(&e.To), take(&e.Cc), take(&e.Bcc)
		if len(part.To) == 0 {
			part.To, part.Cc = part.Cc, nil
		}
		if len(part.To) > 0 {
			result = append(result, part)
			continue
		}
		for _, address := range part.Bcc {
			result = append(result, emailEnvelope{To: []string{address}})
		}
	}
	return result
}

// FormEmailOptions is what the dashboard needs to edit a form's emails.
type FormEmailOptions struct {
	Sender FormEmailSender       `json:"sender"`
	Roles  []FormEmailRoleOption `json:"roles"`
	People []FormEmailPerson     `json:"people"`
}

type FormEmailSender struct {
	// Available is false while the email plugin is off, when nothing is sent.
	Available bool `json:"available"`
	// Own is true when the site sends through its own email setup.
	Own       bool   `json:"own"`
	FromEmail string `json:"from_email"`
}

type FormEmailRoleOption struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type FormEmailPerson struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// LoadFormEmailOptions lists who a site's forms can notify and what address
// the emails come from.
func LoadFormEmailOptions(db *gorm.DB, siteID string) (*FormEmailOptions, error) {
	options := &FormEmailOptions{Roles: []FormEmailRoleOption{}, People: []FormEmailPerson{}}
	if manager := plugins.Get(); manager != nil {
		email, err := manager.SiteEmail(siteID)
		if err != nil {
			return nil, err
		}
		options.Sender = FormEmailSender{Available: email.Available, Own: email.UseOwn, FromEmail: email.FromEmail()}
	}
	if err := db.Model(&models.Role{}).Select("key, name").
		Where(`key = ? OR EXISTS (SELECT 1 FROM role_permissions WHERE role_id = roles.id AND permission = ?)`,
			models.RoleSuperAdmin, viewFormsPermission).
		Order("is_system DESC, created_at, name").Scan(&options.Roles).Error; err != nil {
		return nil, err
	}
	members, err := formEmailMembers(db, siteID, nil)
	if err != nil {
		return nil, err
	}
	for _, member := range members {
		options.People = append(options.People, FormEmailPerson{
			ID: member.ID, Name: member.Name, Email: member.Email, Role: member.SiteRole,
		})
	}
	return options, nil
}
