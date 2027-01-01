package auth_user_conversation

import (
	"context"
	"errors"
	"log"
	"strings"

	"smart-chat/internal/authservice/zitadel"
	"smart-chat/internal/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SyncingValidator validates tokens with the CMS and keeps auth_users in step with the
// user it returns, so users and their roles are managed in the CMS only.
type SyncingValidator struct {
	inner   zitadel.TokenValidator
	service *Service
}

func NewSyncingValidator(inner zitadel.TokenValidator, service *Service) *SyncingValidator {
	return &SyncingValidator{inner: inner, service: service}
}

func (v *SyncingValidator) ValidateToken(ctx context.Context, rawToken string) (*zitadel.ValidateTokenUser, error) {
	user, err := v.inner.ValidateToken(ctx, rawToken)
	if err != nil || user == nil || user.ID == nil || strings.TrimSpace(*user.ID) == "" {
		return user, err
	}
	// The token is valid either way: a failed sync surfaces as the handler's own
	// "auth user not found" or lookup error, not as a bad token.
	if err := v.service.SyncAuthUser(*user.ID, user.Name, user.Email, user.Role); err != nil {
		log.Printf("failed to sync auth user %s: %v", *user.ID, err)
	}
	return user, nil
}

// SyncAuthUser creates or updates the auth user with this id, giving it this role.
// Without a role nothing changes, so a user is never created without one.
func (s *Service) SyncAuthUser(userID string, name, email, roleName *string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return errors.New("user id is required")
	}
	if roleName == nil || strings.TrimSpace(*roleName) == "" {
		return errors.New("role is required")
	}
	role := strings.ToLower(strings.TrimSpace(*roleName))

	return s.db.Transaction(func(tx *gorm.DB) error {
		roleID, err := findOrCreateRole(tx, role)
		if err != nil {
			return err
		}
		user := models.AuthUser{ZitadelUserID: userID, Name: name, Email: email, RoleID: roleID}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "zitadel_user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"name", "email", "role_id"}),
		}).Create(&user).Error
	})
}

// findOrCreateRole matches role names case-insensitively, as the role checks do.
func findOrCreateRole(tx *gorm.DB, name string) (uint, error) {
	var role models.AuthRole
	err := tx.Where("UPPER(name) = ?", strings.ToUpper(name)).Take(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Another request may create it at the same moment: ignore that and read it back.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.AuthRole{Name: name}).Error; err != nil {
			return 0, err
		}
		err = tx.Where("UPPER(name) = ?", strings.ToUpper(name)).Take(&role).Error
	}
	return role.RoleID, err
}
