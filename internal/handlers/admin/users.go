package admin

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	httprequest "github.com/walnut-cms/walnutcms/internal/handlers/request"
	apiresponse "github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/security/email"
	"github.com/walnut-cms/walnutcms/internal/security/passwords"
	"github.com/walnut-cms/walnutcms/internal/services"
)

var (
	errProtectedUser    = errors.New("only a super admin can modify this account")
	errCannotAssignRole = errors.New("cannot assign role")
	errAlreadyJoined    = errors.New("user has already set a password")
	errCannotSignIn     = errors.New("user cannot sign in")
)

// isValidRole reports whether role exists in the DB-backed roles table. Roles are
// editable at runtime, so validation must consult the table rather than a fixed
// enum (otherwise custom roles could never be assigned to users).
func (h *Handler) isValidRole(role string) bool {
	if role == "" {
		return false
	}
	var count int64
	h.db.Model(&models.Role{}).Where("key = ?", role).Count(&count)
	return count > 0
}

// isElevatedRole reports whether role grants global administrative access and
// therefore may only be assigned by a super admin.
func isElevatedRole(role string) bool {
	return role == string(models.RoleSuperAdmin) || role == string(models.RoleAdmin)
}

// canAssignRole reports whether the actor on the request may grant targetRole.
// Role assignment requires users:assign_roles, and to prevent privilege
// escalation through custom roles the target role's permissions must also be a
// subset of the actor's own. Super admins may assign any role.
func canAssignRole(r *http.Request, targetRole string) bool {
	actor := middleware.GetUser(r.Context())
	if actor == nil {
		return false
	}
	if actor.Role == string(models.RoleSuperAdmin) {
		return true
	}
	if !middleware.HasPermission(actor.Role, middleware.PermAssignRoles) {
		return false
	}
	actorPerms := make(map[string]bool)
	for _, p := range middleware.PermissionsForRole(actor.Role) {
		actorPerms[p] = true
	}
	for _, p := range middleware.PermissionsForRole(targetRole) {
		if !actorPerms[p] {
			return false
		}
	}
	return true
}

type UserListResponse struct {
	Data       []UserDetailResponse `json:"data"`
	Total      int64                `json:"total"`
	Page       int                  `json:"page"`
	PerPage    int                  `json:"per_page"`
	TotalPages int                  `json:"total_pages"`
	// InvitationsAvailable reports whether new users can be emailed a link to
	// set their password.
	InvitationsAvailable bool `json:"invitations_available"`
}

type UserDetailResponse struct {
	ID                 string     `json:"id"`
	Email              string     `json:"email"`
	Name               string     `json:"name"`
	Role               string     `json:"role"`
	IsVerified         bool       `json:"is_verified"`
	IsApproved         bool       `json:"is_approved"`
	IsActive           bool       `json:"is_active"`
	MustChangePassword bool       `json:"must_change_password"`
	TwoFactorEnabled   bool       `json:"two_factor_enabled"`
	LastLoginAt        *time.Time `json:"last_login_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type UpdateUserRequest struct {
	Name       *string `json:"name,omitempty"`
	Role       *string `json:"role,omitempty"`
	IsVerified *bool   `json:"is_verified,omitempty"`
	IsApproved *bool   `json:"is_approved,omitempty"`
	IsActive   *bool   `json:"is_active,omitempty"`
}

type CreateUserRequest struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	// Password may be empty when email is configured: the invitation then
	// lets the person set their first password.
	Password string `json:"password"`
	Role     string `json:"role,omitempty"`
	SiteID   string `json:"site_id,omitempty"`
}

type CreateUserResponse struct {
	UserDetailResponse
	InvitationSent bool `json:"invitation_sent"`
}

type UserSiteRoleRequest struct {
	SiteID string `json:"site_id"`
	Role   string `json:"role"`
}

func (h *Handler) GetUsers(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	perPage := 20
	offset := (page - 1) * perPage

	search := r.URL.Query().Get("search")
	roleFilter := r.URL.Query().Get("role")
	statusFilter := r.URL.Query().Get("status")

	query := h.db.Model(&models.User{})

	if search != "" {
		query = query.Where("email ILIKE ? OR name ILIKE ?", "%"+search+"%", "%"+search+"%")
	}

	if roleFilter != "" {
		query = query.Where("role = ?", roleFilter)
	}

	switch statusFilter {
	case "active":
		query = query.Where("is_active = ? AND is_approved = ?", true, true)
	case "pending":
		query = query.Where("is_approved = ?", false)
	case "disabled":
		query = query.Where("is_active = ?", false)
	}

	var total int64
	query.Count(&total)

	var users []models.User
	if err := query.Order("created_at DESC").Offset(offset).Limit(perPage).Find(&users).Error; err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch users")
		return
	}

	response := UserListResponse{
		Data:    make([]UserDetailResponse, len(users)),
		Total:   total,
		Page:    page,
		PerPage: perPage,

		InvitationsAvailable: emailServiceFactory().IsConfigured(),
	}

	totalPages := int(total) / perPage
	if int(total)%perPage > 0 {
		totalPages++
	}
	response.TotalPages = totalPages
	twoFactorUsers := h.enabledTwoFactorUsers(users)

	for i, user := range users {
		response.Data[i] = UserDetailResponse{
			ID:                 user.ID,
			Email:              user.Email,
			Name:               user.Name,
			Role:               user.Role,
			IsVerified:         user.IsVerified,
			IsApproved:         user.IsApproved,
			IsActive:           user.IsActive,
			MustChangePassword: user.MustChangePassword,
			TwoFactorEnabled:   twoFactorUsers[user.ID],
			LastLoginAt:        user.LastLoginAt,
			CreatedAt:          user.CreatedAt,
			UpdatedAt:          user.UpdatedAt,
		}
	}

	apiresponse.JSON(w, http.StatusOK, response)
}

func (h *Handler) GetUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")

	var user models.User
	if err := h.db.First(&user, "id = ?", userID).Error; err != nil {
		apiresponse.NotFound(w, "User")
		return
	}

	var userSites []models.UserSite
	h.db.Where("user_id = ?", user.ID).Find(&userSites)

	response := map[string]interface{}{
		"id":                   user.ID,
		"email":                user.Email,
		"name":                 user.Name,
		"role":                 user.Role,
		"is_verified":          user.IsVerified,
		"is_approved":          user.IsApproved,
		"is_active":            user.IsActive,
		"must_change_password": user.MustChangePassword,
		"two_factor_enabled":   userHasTwoFactor(user.ID),
		"last_login_at":        user.LastLoginAt,
		"created_at":           user.CreatedAt,
		"updated_at":           user.UpdatedAt,
		"site_roles":           userSites,
	}

	apiresponse.JSON(w, http.StatusOK, response)
}

func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")
	currentUser := middleware.GetUser(r.Context())

	var req UpdateUserRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	if req.Role != nil {
		// Users may never change their own role.
		if currentUser.ID == userID && currentUser.Role != string(models.RoleSuperAdmin) {
			apiresponse.Forbidden(w, "You cannot change your own role")
			return
		}
		// Only super admins may grant elevated roles; otherwise a regular admin
		// (which has users:manage) could promote any account to super_admin.
		if isElevatedRole(*req.Role) && currentUser.Role != string(models.RoleSuperAdmin) {
			apiresponse.Forbidden(w, "Only a super admin can assign admin or super admin roles")
			return
		}
		if !h.isValidRole(*req.Role) {
			apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Invalid role")
			return
		}
	}

	var user models.User
	var previousRole string
	emailConfigured := emailServiceFactory().IsConfigured()
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := services.LockAccountAccess(tx); err != nil {
			return err
		}
		accessPolicy, err := services.ReadAccountAccessPolicy(tx)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
			return err
		}
		if user.Role == string(models.RoleSuperAdmin) && currentUser.Role != string(models.RoleSuperAdmin) {
			return errProtectedUser
		}
		previousRole = user.Role
		if req.Role != nil && *req.Role != previousRole && !canAssignRole(r, *req.Role) {
			return errCannotAssignRole
		}
		wasUsableSuperAdmin := accessPolicy.IsUsableSuperAdmin(&user)
		wasApproved := user.IsApproved

		if req.Name != nil {
			user.Name = *req.Name
		}
		if req.Role != nil {
			user.Role = *req.Role
		}
		if req.IsVerified != nil {
			if *req.IsVerified != user.IsVerified {
				if err := services.InvalidateEmailVerificationTokens(tx, user.ID); err != nil {
					return err
				}
			}
			user.IsVerified = *req.IsVerified
		}
		if req.IsApproved != nil {
			user.IsApproved = *req.IsApproved
		}
		if req.IsActive != nil {
			user.IsActive = *req.IsActive
		}

		if err := services.AssertRoleChangeAllowedBySiteLimit(tx, user.ID, previousRole, user.Role); err != nil {
			return err
		}
		if wasUsableSuperAdmin && !accessPolicy.IsUsableSuperAdmin(&user) {
			if err := services.AssertUsableSuperAdminRemains(tx, accessPolicy, user.ID); err != nil {
				return err
			}
		}
		if err := tx.Save(&user).Error; err != nil {
			return err
		}
		if emailConfigured && !wasApproved && user.IsApproved {
			return services.QueueAccountApprovedEmail(tx, &user)
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		apiresponse.NotFound(w, "User")
		return
	}
	if errors.Is(err, errProtectedUser) {
		apiresponse.Forbidden(w, "Only a super admin can modify a super admin account")
		return
	}
	if errors.Is(err, services.ErrLastUsableSuperAdmin) {
		apiresponse.Forbidden(w, "Cannot lock out the last super admin who can sign in")
		return
	}
	if errors.Is(err, errCannotAssignRole) {
		apiresponse.Forbidden(w, "You don't have permission to assign this role")
		return
	}
	if errors.Is(err, services.ErrSingleSiteLimit) {
		writeSingleSiteLimit(w)
		return
	}
	if err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to update user")
		return
	}

	if req.Name != nil {
		h.refreshBylines(h.db.WithContext(r.Context()), user.ID)
	}
	if user.Role != previousRole {
		auditLog(r, models.AuditActionUpdate, "user", user.ID, "",
			map[string]interface{}{"role": previousRole},
			map[string]interface{}{"role": user.Role},
		)
	}

	response := UserDetailResponse{
		ID:                 user.ID,
		Email:              user.Email,
		Name:               user.Name,
		Role:               user.Role,
		IsVerified:         user.IsVerified,
		IsApproved:         user.IsApproved,
		IsActive:           user.IsActive,
		MustChangePassword: user.MustChangePassword,
		LastLoginAt:        user.LastLoginAt,
		CreatedAt:          user.CreatedAt,
		UpdatedAt:          user.UpdatedAt,
	}

	apiresponse.JSON(w, http.StatusOK, response)
}

func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")
	currentUser := middleware.GetUser(r.Context())

	if currentUser.ID == userID {
		apiresponse.Forbidden(w, "You cannot delete your own account")
		return
	}

	var user models.User
	var bylineSites []string
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := services.LockAccountAccess(tx); err != nil {
			return err
		}
		accessPolicy, err := services.ReadAccountAccessPolicy(tx)
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
			return err
		}
		if isElevatedRole(user.Role) && currentUser.Role != string(models.RoleSuperAdmin) {
			return errProtectedUser
		}
		if accessPolicy.IsUsableSuperAdmin(&user) {
			if err := services.AssertUsableSuperAdminRemains(tx, accessPolicy, user.ID); err != nil {
				return err
			}
		}
		// Their entries lose the byline with the account, so find the sites
		// that show it first.
		if bylineSites, err = services.SitesPublishingAuthor(tx, user.ID); err != nil {
			return err
		}
		return tx.Delete(&user).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		apiresponse.NotFound(w, "User")
		return
	}
	if errors.Is(err, errProtectedUser) {
		apiresponse.Forbidden(w, "Only a super admin can delete an elevated account")
		return
	}
	if errors.Is(err, services.ErrLastUsableSuperAdmin) {
		apiresponse.Forbidden(w, "Cannot delete the last super admin who can sign in")
		return
	}
	if err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to delete user")
		return
	}

	invalidateSites(bylineSites)
	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "User deleted successfully"})
}

func (h *Handler) GetPendingUsers(w http.ResponseWriter, r *http.Request) {
	var users []models.User
	if err := h.db.Where("is_approved = ?", false).Order("created_at DESC").Find(&users).Error; err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch pending users")
		return
	}

	response := make([]UserDetailResponse, len(users))
	twoFactorUsers := h.enabledTwoFactorUsers(users)
	for i, user := range users {
		response[i] = UserDetailResponse{
			ID:                 user.ID,
			Email:              user.Email,
			Name:               user.Name,
			Role:               user.Role,
			IsVerified:         user.IsVerified,
			IsApproved:         user.IsApproved,
			IsActive:           user.IsActive,
			MustChangePassword: user.MustChangePassword,
			TwoFactorEnabled:   twoFactorUsers[user.ID],
			LastLoginAt:        user.LastLoginAt,
			CreatedAt:          user.CreatedAt,
			UpdatedAt:          user.UpdatedAt,
		}
	}

	apiresponse.JSON(w, http.StatusOK, response)
}

func (h *Handler) enabledTwoFactorUsers(users []models.User) map[string]bool {
	result := make(map[string]bool, len(users))
	if len(users) == 0 {
		return result
	}
	ids := make([]string, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	var enabledIDs []string
	if err := h.db.Model(&models.UserTOTPCredential{}).
		Where("user_id IN ? AND enabled_at IS NOT NULL AND secret_ciphertext <> ''", ids).
		Pluck("user_id", &enabledIDs).Error; err != nil {
		return result
	}
	for _, id := range enabledIDs {
		result[id] = true
	}
	return result
}

func userHasTwoFactor(userID string) bool {
	enabled, _ := services.IsTwoFactorEnabled(userID)
	return enabled
}

func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	currentUser := middleware.GetUser(r.Context())

	var req CreateUserRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	emailConfigured := emailServiceFactory().IsConfigured()
	if req.Email == "" || req.Name == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Name and email are required")
		return
	}
	if req.Password == "" && !emailConfigured {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "A password is required when email is not configured")
		return
	}

	normalizedEmail, err := email.Normalize(req.Email)
	if err != nil {
		apiresponse.ValidationError(w, email.NormalizeErrorMessage(err), map[string]interface{}{
			"email": email.NormalizeErrorMessage(err),
		})
		return
	}
	req.Email = normalizedEmail
	if req.Password != "" {
		if err := passwords.Validate(req.Password); err != nil {
			writeWeakPassword(w, err)
			return
		}
	}

	role := req.Role
	if role == "" {
		role = services.GetSettings().GetDefaultUserRole()
	}

	if !h.isValidRole(role) {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Invalid role")
		return
	}

	// Only super admins may create admin or super admin accounts, preventing a
	// regular admin from minting an elevated account to escalate privileges.
	if isElevatedRole(role) && (currentUser == nil || currentUser.Role != string(models.RoleSuperAdmin)) {
		apiresponse.Forbidden(w, "Only a super admin can create admin or super admin accounts")
		return
	}

	// Assigning a role at creation requires users:assign_roles and may not exceed
	// the creator's own permissions.
	if !canAssignRole(r, role) {
		apiresponse.Forbidden(w, "You don't have permission to assign this role")
		return
	}

	// Super admins reach every site without a membership. Every other role,
	// including admin, needs a user_sites row to open a site.
	siteID := req.SiteID
	if role == string(models.RoleSuperAdmin) {
		siteID = ""
	}

	if role != string(models.RoleSuperAdmin) && siteID == "" {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "A site assignment is required for this role")
		return
	}

	var existingUser models.User
	if h.db.Where("email = ?", req.Email).First(&existingUser).Error == nil {
		apiresponse.Error(w, http.StatusConflict, "email_exists", "An account with this email already exists")
		return
	}

	if siteID != "" {
		var site models.Site
		if err := h.db.First(&site, "id = ?", siteID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Selected site not found")
				return
			}

			apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to validate site")
			return
		}
	}

	user := models.User{
		Email:              req.Email,
		Name:               req.Name,
		Role:               role,
		IsVerified:         true,
		IsApproved:         true,
		IsActive:           true,
		MustChangePassword: true,
	}

	if req.Password != "" {
		if err := user.SetPassword(req.Password); err != nil {
			if writeWeakPassword(w, err) {
				return
			}
			apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to process password")
			return
		}
	}

	instanceName := services.GetSettings().GetSiteName()
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&user).Error; err != nil {
			return err
		}

		if siteID != "" {
			userSite := models.UserSite{
				UserID: user.ID,
				SiteID: siteID,
				Role:   role,
			}
			if err := tx.Create(&userSite).Error; err != nil {
				return err
			}
		}

		if emailConfigured {
			return services.QueueUserInvitation(tx, &user, instanceName)
		}
		return nil
	}); err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to create user")
		return
	}

	auditLog(r, models.AuditActionCreate, "user", user.ID, siteID, nil, map[string]interface{}{
		"email": user.Email,
		"role":  user.Role,
	})

	response := CreateUserResponse{
		UserDetailResponse: UserDetailResponse{
			ID:                 user.ID,
			Email:              user.Email,
			Name:               user.Name,
			Role:               user.Role,
			IsVerified:         user.IsVerified,
			IsApproved:         user.IsApproved,
			IsActive:           user.IsActive,
			MustChangePassword: user.MustChangePassword,
			LastLoginAt:        user.LastLoginAt,
			CreatedAt:          user.CreatedAt,
			UpdatedAt:          user.UpdatedAt,
		},
		InvitationSent: emailConfigured,
	}

	apiresponse.JSON(w, http.StatusCreated, response)
}

// SendUserInvitation emails a new link to someone who has not set their own
// password yet. Earlier links stop working.
func (h *Handler) SendUserInvitation(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")

	if !emailServiceFactory().IsConfigured() {
		apiresponse.Error(w, http.StatusServiceUnavailable, "plugin_unavailable", "The global email plugin is unavailable")
		return
	}

	instanceName := services.GetSettings().GetSiteName()
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", userID).Error; err != nil {
			return err
		}
		if isElevatedRole(user.Role) && !canAssignRole(r, user.Role) {
			return errProtectedUser
		}
		if !user.MustChangePassword {
			return errAlreadyJoined
		}
		policy, err := services.ReadAccountAccessPolicy(tx)
		if err != nil {
			return err
		}
		if policy.Check(&user) != services.AccountAccessAllowed {
			return errCannotSignIn
		}
		return services.QueueUserInvitation(tx, &user, instanceName)
	})
	switch {
	case err == nil:
		apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "Invitation sent"})
	case errors.Is(err, gorm.ErrRecordNotFound):
		apiresponse.NotFound(w, "User")
	case errors.Is(err, errProtectedUser):
		apiresponse.Forbidden(w, "You don't have permission to invite this user")
	case errors.Is(err, errAlreadyJoined):
		apiresponse.Error(w, http.StatusConflict, "invitation_not_pending", "This user has already set their password")
	case errors.Is(err, errCannotSignIn):
		apiresponse.Error(w, http.StatusConflict, "account_unavailable", "This user cannot sign in. Enable or approve the account first.")
	default:
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to send invitation")
	}
}

func (h *Handler) ApproveUser(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")

	var user models.User
	if err := h.db.First(&user, "id = ?", userID).Error; err != nil {
		apiresponse.NotFound(w, "User")
		return
	}
	if isElevatedRole(user.Role) && !canAssignRole(r, user.Role) {
		apiresponse.Forbidden(w, "You don't have permission to approve this user")
		return
	}

	wasApproved := user.IsApproved
	user.IsApproved = true
	emailConfigured := emailServiceFactory().IsConfigured()
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&user).Error; err != nil {
			return err
		}
		if emailConfigured && !wasApproved {
			return services.QueueAccountApprovedEmail(tx, &user)
		}
		return nil
	}); err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to approve user")
		return
	}

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "User approved successfully"})
}

func (h *Handler) GetUserSiteRoles(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")

	var userSites []models.UserSite
	if err := h.db.Where("user_id = ?", userID).Preload("Site").Find(&userSites).Error; err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch user site roles")
		return
	}

	apiresponse.JSON(w, http.StatusOK, userSites)
}

func (h *Handler) SetUserSiteRole(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")

	var req UserSiteRoleRequest
	if !httprequest.DecodeJSON(w, r, &req) {
		return
	}

	// Site roles may be any defined role except super_admin, which is a global-only
	// role and is not meaningful when scoped to a single site.
	if req.Role == string(models.RoleSuperAdmin) || !h.isValidRole(req.Role) {
		apiresponse.Error(w, http.StatusBadRequest, "validation_error", "Invalid role")
		return
	}

	// Assigning a site role requires users:assign_roles and may not exceed the
	// assigner's own permissions.
	if !canAssignRole(r, req.Role) {
		apiresponse.Forbidden(w, "You don't have permission to assign this role")
		return
	}

	var site models.Site
	if err := h.db.First(&site, "id = ?", req.SiteID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiresponse.NotFound(w, "Site")
			return
		}
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to validate site")
		return
	}

	var userSite models.UserSite
	emailConfigured := emailServiceFactory().IsConfigured()
	err := h.db.Transaction(func(tx *gorm.DB) error {
		// The user row lock serializes membership and role writes for this user,
		// so concurrent assignments cannot both pass the single-site check.
		var targetUser models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&targetUser, "id = ?", userID).Error; err != nil {
			return err
		}
		result := tx.Where("user_id = ? AND site_id = ?", userID, req.SiteID).Limit(1).Find(&userSite)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected > 0 {
			userSite.Role = req.Role
			return tx.Save(&userSite).Error
		}
		if err := services.AssertSiteMembershipAddAllowed(tx, userID, targetUser.Role, req.SiteID); err != nil {
			return err
		}
		userSite = models.UserSite{
			UserID: userID,
			SiteID: req.SiteID,
			Role:   req.Role,
		}
		if err := tx.Create(&userSite).Error; err != nil {
			return err
		}
		if emailConfigured {
			return services.QueueSiteAccessGrantedEmail(tx, &targetUser, &site)
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		apiresponse.NotFound(w, "User")
		return
	}
	if errors.Is(err, services.ErrSingleSiteLimit) {
		writeSingleSiteLimit(w)
		return
	}
	if err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to save site role")
		return
	}

	apiresponse.JSON(w, http.StatusOK, userSite)
}

func (h *Handler) RemoveUserSiteRole(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")
	siteID := chi.URLParam(r, "siteId")

	var userSite models.UserSite
	if err := h.db.Where("user_id = ? AND site_id = ?", userID, siteID).First(&userSite).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			apiresponse.NotFound(w, "Site role")
			return
		}
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to fetch site role")
		return
	}
	if !canAssignRole(r, userSite.Role) {
		apiresponse.Forbidden(w, "You don't have permission to remove this site role")
		return
	}

	if err := h.db.Delete(&userSite).Error; err != nil {
		apiresponse.Error(w, http.StatusInternalServerError, "server_error", "Failed to remove site role")
		return
	}

	apiresponse.JSON(w, http.StatusOK, map[string]string{"message": "Site role removed successfully"})
}

func writeSingleSiteLimit(w http.ResponseWriter) {
	apiresponse.Error(w, http.StatusConflict, "single_site_limit",
		"One site per person is on, so people without an admin role can belong to only one site. Remove their other site membership first.")
}
