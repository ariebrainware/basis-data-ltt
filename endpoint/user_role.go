package endpoint

import (
	"fmt"
	"strings"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// UpdateUserRoleRequest is the payload for assigning a role to a user.
type UpdateUserRoleRequest struct {
	RoleID uint32 `json:"role_id" binding:"required" example:"6"`
}

// UpdateUserRole godoc
// @Summary      Assign a role to a user (admin only)
// @Description  Change a user's role, e.g. to Front Desk (6) or Back Office (7). The user's sessions are revoked so the new permissions apply on their next login.
// @Tags         Authentication
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path int true "User ID"
// @Param        request body UpdateUserRoleRequest true "New role"
// @Success      200 {object} util.APIResponse "Role updated"
// @Failure      400 {object} util.APIResponse "Invalid request or role"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      404 {object} util.APIResponse "User not found"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /user/{id}/role [patch]
func UpdateUserRole(c *gin.Context) {
	uid, err := parseIDParam(c)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: err.Error(), Err: err})
		return
	}

	var req UpdateUserRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid request payload", Err: err})
		return
	}
	if !model.IsAssignableRole(req.RoleID) {
		util.CallUserError(c, util.APIErrorParams{Msg: "Unknown role", Err: fmt.Errorf("role %d is not assignable", req.RoleID)})
		return
	}

	// Stop an admin from removing their own admin access and locking
	// everyone out of user management.
	if currentID, ok := middleware.GetUserID(c); ok && currentID == uid && req.RoleID != model.RoleAdmin {
		util.CallUserError(c, util.APIErrorParams{Msg: "You cannot change your own role", Err: fmt.Errorf("self role change refused")})
		return
	}

	db := middleware.GetDB(c)
	if db == nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Database connection not available", Err: fmt.Errorf("db is nil")})
		return
	}

	var user model.User
	if err := db.First(&user, uid).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			util.CallErrorNotFound(c, util.APIErrorParams{Msg: "User not found", Err: err})
			return
		}
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to retrieve user", Err: err})
		return
	}

	if user.RoleID != req.RoleID {
		if req.RoleID == model.RoleTherapist && !hasTherapistRecord(c, db, user.Email) {
			return
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&user).Update("role_id", req.RoleID).Error; err != nil {
				return err
			}
			// Sessions cache "userID:roleID", so revoke them to apply the new role.
			return revokeUserSessions(tx, user.ID)
		})
		if err != nil {
			util.CallServerError(c, util.APIErrorParams{Msg: "Failed to update role", Err: err})
			return
		}
		user.RoleID = req.RoleID
	}

	util.CallSuccessOK(c, util.APISuccessParams{Msg: "Role updated", Data: user})
}

// hasTherapistRecord reports whether a therapist row exists for email.
// Therapist logins load that row, so a user without one could not log in
// after being given the Therapist role; it responds with an error if not.
func hasTherapistRecord(c *gin.Context, db *gorm.DB, email string) bool {
	var count int64
	if err := db.Model(&model.Therapist{}).Where("email = ?", email).Count(&count).Error; err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to check therapist record", Err: err})
		return false
	}
	if count == 0 {
		util.CallUserError(c, util.APIErrorParams{
			Msg: "This user has no therapist record. Register them as a therapist instead.",
			Err: fmt.Errorf("no therapist record for user"),
		})
		return false
	}
	return true
}

// staffRoles are the roles an admin can create an account for directly.
// Therapist accounts are created through therapist registration, which also
// creates the therapist record.
var staffRoles = map[uint32]bool{
	model.RoleAdmin:      true,
	model.RoleFrontDesk:  true,
	model.RoleBackOffice: true,
}

// CreateUserRequest is the payload for creating a staff account.
type CreateUserRequest struct {
	Name   string `json:"name" binding:"required" example:"Wulan"`
	Email  string `json:"email" binding:"required,email" example:"wulan@example.com"`
	RoleID uint32 `json:"role_id" binding:"required" example:"6"`
	// Password is optional; when set it must be at least 8 characters. When
	// empty the shared default password is used and the user must change it
	// before they can use the rest of the API.
	Password string `json:"password" binding:"omitempty,min=8" example:"temporarypass"`
}

// CreateUser godoc
// @Summary      Create a staff account (admin only)
// @Description  Create an Admin, Front Desk (6) or Back Office (7) account. When password is empty the shared default password is used and the user must change it on first login.
// @Tags         Authentication
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        request body CreateUserRequest true "New account"
// @Success      200 {object} util.APIResponse "User created"
// @Failure      400 {object} util.APIResponse "Invalid request, role or email already exists"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /user [post]
func CreateUser(c *gin.Context) {
	var req CreateUserRequest
	if !bindJSONOrRespond(c, &req, "Invalid request payload") {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Name == "" {
		util.CallUserError(c, util.APIErrorParams{Msg: "Name is required", Err: fmt.Errorf("empty name")})
		return
	}
	if !staffRoles[req.RoleID] {
		util.CallUserError(c, util.APIErrorParams{Msg: "Role must be Admin, Front Desk or Back Office", Err: fmt.Errorf("role %d cannot be created here", req.RoleID)})
		return
	}

	// An explicit password is length-checked by the binding. The default is
	// exempt: it only gets the user as far as the forced password change.
	usesDefault := req.Password == ""
	password := req.Password
	if usesDefault {
		password = defaultUserPassword()
	}

	db, ok := getDBOrRespond(c)
	if !ok {
		return
	}
	if !ensureEmailAvailable(c, db, req.Email) {
		return
	}
	hashed, salt, ok := hashPasswordForSignup(c, password)
	if !ok {
		return
	}

	user := model.User{
		Name:         req.Name,
		Email:        req.Email,
		Password:     hashed,
		PasswordSalt: salt,
		RoleID:       req.RoleID,

		MustChangePassword: usesDefault,
	}
	if !createUserOrRespond(c, db, &user) {
		return
	}

	createdBy, _ := middleware.GetUserID(c)
	util.LogSecurityEvent(util.SecurityEvent{
		EventType: util.EventSignupSuccess,
		UserID:    fmt.Sprintf("%d", user.ID),
		Email:     user.Email,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Message:   fmt.Sprintf("User created by admin %d with role %d", createdBy, user.RoleID),
	})

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg: "User created",
		Data: gin.H{
			"user":                 user,
			"must_change_password": usesDefault,
		},
	})
}
