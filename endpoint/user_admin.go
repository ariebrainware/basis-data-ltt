package endpoint

import (
	"fmt"
	"time"

	"github.com/ariebrainware/basis-data-ltt/middleware"
	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// UpdateUserStatusRequest is the payload for activating or deactivating a user.
type UpdateUserStatusRequest struct {
	Active *bool `json:"active" binding:"required" example:"false"`
}

// ResetUserPasswordRequest is the payload for an admin password reset.
type ResetUserPasswordRequest struct {
	// Password is optional. When empty the shared default password is set and
	// the user must change it on their next login.
	Password string `json:"password" binding:"omitempty,min=8" example:"temporarypass"`
}

// loadTargetUser parses the :id param and loads that user, responding on error.
// It refuses to act on the calling admin's own account.
func loadTargetUser(c *gin.Context, selfMsg string) (*gorm.DB, *model.User, bool) {
	uid, err := parseIDParam(c)
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: err.Error(), Err: err})
		return nil, nil, false
	}
	if currentID, ok := middleware.GetUserID(c); ok && currentID == uid {
		util.CallUserError(c, util.APIErrorParams{Msg: selfMsg, Err: fmt.Errorf("action on own account refused")})
		return nil, nil, false
	}
	db, ok := getDBOrRespond(c)
	if !ok {
		return nil, nil, false
	}
	user, ok := fetchUserByID(c, db, uid)
	if !ok {
		return nil, nil, false
	}
	return db, user, true
}

func logAdminUserAction(c *gin.Context, event util.SecurityEventType, user *model.User, message string) {
	adminID, _ := middleware.GetUserID(c)
	util.LogSecurityEvent(util.SecurityEvent{
		EventType: event,
		UserID:    fmt.Sprintf("%d", user.ID),
		Email:     user.Email,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Message:   fmt.Sprintf("admin %d: %s", adminID, message),
	})
}

// UpdateUserStatus godoc
// @Summary      Activate or deactivate a user (admin only)
// @Description  A deactivated user cannot log in and is logged out immediately. Their data is kept and the account can be activated again. An admin cannot deactivate their own account.
// @Tags         Authentication
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path int true "User ID"
// @Param        request body UpdateUserStatusRequest true "New status"
// @Success      200 {object} util.APIResponse "Status updated"
// @Failure      400 {object} util.APIResponse "Invalid request"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      404 {object} util.APIResponse "User not found"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /user/{id}/status [patch]
func UpdateUserStatus(c *gin.Context) {
	var req UpdateUserStatusRequest
	if !bindJSONOrRespond(c, &req, "Invalid request payload") {
		return
	}
	db, user, ok := loadTargetUser(c, "You cannot deactivate your own account")
	if !ok {
		return
	}

	var deactivatedAt *time.Time
	if !*req.Active {
		if user.DeactivatedAt != nil {
			deactivatedAt = user.DeactivatedAt
		} else {
			now := time.Now()
			deactivatedAt = &now
		}
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(user).Update("deactivated_at", deactivatedAt).Error; err != nil {
			return err
		}
		if !*req.Active {
			return revokeUserSessions(tx, user.ID)
		}
		return nil
	})
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to update user status", Err: err})
		return
	}
	user.DeactivatedAt = deactivatedAt

	if *req.Active {
		logAdminUserAction(c, util.EventAccountActivated, user, "account activated")
		util.CallSuccessOK(c, util.APISuccessParams{Msg: "User activated", Data: user})
		return
	}
	logAdminUserAction(c, util.EventAccountDeactivated, user, "account deactivated")
	util.CallSuccessOK(c, util.APISuccessParams{Msg: "User deactivated", Data: user})
}

// ResetUserPassword godoc
// @Summary      Reset a user's password (admin only)
// @Description  Sets a new password for the user, logs them out and unlocks the account if it was locked after failed logins. When password is empty the shared default password is used and the user must change it on their next login.
// @Tags         Authentication
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Security     SessionToken
// @Param        id path int true "User ID"
// @Param        request body ResetUserPasswordRequest false "New password (optional)"
// @Success      200 {object} util.APIResponse "Password reset"
// @Failure      400 {object} util.APIResponse "Invalid request"
// @Failure      401 {object} util.APIResponse "Unauthorized"
// @Failure      404 {object} util.APIResponse "User not found"
// @Failure      500 {object} util.APIResponse "Server error"
// @Router       /user/{id}/reset-password [post]
func ResetUserPassword(c *gin.Context) {
	var req ResetUserPasswordRequest
	// The body is optional: an empty body means "reset to the default password".
	if c.Request.ContentLength != 0 {
		if !bindJSONOrRespond(c, &req, "Invalid request payload") {
			return
		}
	}
	usesDefault := req.Password == ""
	password := req.Password
	if usesDefault {
		password = defaultUserPassword()
	}

	db, user, ok := loadTargetUser(c, "Use your profile page to change your own password")
	if !ok {
		return
	}

	hashed, salt, ok := hashPasswordForSignup(c, password)
	if !ok {
		return
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(user).Updates(map[string]interface{}{
			"password":             hashed,
			"password_salt":        salt,
			"failed_attempts":      0,
			"locked_until":         nil,
			"must_change_password": usesDefault,
		}).Error; err != nil {
			return err
		}
		return revokeUserSessions(tx, user.ID)
	})
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to reset password", Err: err})
		return
	}
	logAdminUserAction(c, util.EventPasswordChanged, user, "password reset by admin")

	util.CallSuccessOK(c, util.APISuccessParams{
		Msg: "Password reset",
		Data: gin.H{
			"user_id":              user.ID,
			"must_change_password": usesDefault,
		},
	})
}
