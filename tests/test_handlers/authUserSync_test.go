package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"smart-chat/internal/authservice/zitadel"
	"smart-chat/internal/handlers"
	"smart-chat/internal/models"
	authUserConversation "smart-chat/internal/services/auth_user_conversation"
	"smart-chat/tests/utils"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

// cmsValidator answers like the ITT CMS's /token/validate.
type cmsValidator struct {
	user *zitadel.ValidateTokenUser
	err  error
}

func (m *cmsValidator) ValidateToken(_ context.Context, _ string) (*zitadel.ValidateTokenUser, error) {
	return m.user, m.err
}

func cmsUser(id, name, role string) *zitadel.ValidateTokenUser {
	email := id + "@example.com"
	return &zitadel.ValidateTokenUser{ID: &id, Name: &name, Email: &email, Role: &role}
}

func getAgents(t *testing.T, router *gin.Engine) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/agents", nil)
	req.Header.Set("Authorization", "Bearer cms-token")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	return resp.Code
}

func TestSyncingValidatorCreatesAndUpdatesAuthUser(t *testing.T) {
	db, teardown := utils.SetupTestDB()
	defer teardown()
	gin.SetMode(gin.TestMode)

	service := authUserConversation.NewService(db)
	inner := &cmsValidator{user: cmsUser("cms-sync-1", "Asha Verma", "agent")}
	router := gin.New()
	router.GET("/agents", handlers.GetAgentsHandler(service, authUserConversation.NewSyncingValidator(inner, service)))

	// A new CMS agent is created on first use, and is not an admin.
	assert.Equal(t, http.StatusForbidden, getAgents(t, router))
	var user models.AuthUser
	assert.NoError(t, db.Where("zitadel_user_id = ?", "cms-sync-1").Take(&user).Error)
	assert.Equal(t, "Asha Verma", *user.Name)

	// Promoted in the CMS: the same row now has the admin role and the new name.
	inner.user = cmsUser("cms-sync-1", "Asha V", "admin")
	assert.Equal(t, http.StatusOK, getAgents(t, router))
	var users []models.AuthUser
	assert.NoError(t, db.Where("zitadel_user_id = ?", "cms-sync-1").Find(&users).Error)
	assert.Len(t, users, 1)
	assert.Equal(t, "Asha V", *users[0].Name)

	var roles int64
	db.Model(&models.AuthRole{}).Count(&roles)
	assert.Equal(t, int64(2), roles)
}

func TestSyncingValidatorReusesRoleRegardlessOfCase(t *testing.T) {
	db, teardown := utils.SetupTestDB()
	defer teardown()

	assert.NoError(t, db.Create(&models.AuthRole{Name: "ADMIN"}).Error)
	service := authUserConversation.NewService(db)
	role := "admin"
	assert.NoError(t, service.SyncAuthUser("cms-sync-2", nil, nil, &role))

	var roles int64
	db.Model(&models.AuthRole{}).Count(&roles)
	assert.Equal(t, int64(1), roles)
	isAdmin, err := service.IsAdminByZitadelUserID("cms-sync-2")
	assert.NoError(t, err)
	assert.True(t, isAdmin)
}

func TestSyncingValidatorSkipsRejectedTokensAndMissingRoles(t *testing.T) {
	db, teardown := utils.SetupTestDB()
	defer teardown()

	service := authUserConversation.NewService(db)
	inner := &cmsValidator{err: errors.New("Your session has expired")}
	validator := authUserConversation.NewSyncingValidator(inner, service)

	_, err := validator.ValidateToken(context.Background(), "token")
	assert.Error(t, err)

	id := "cms-sync-3"
	inner.err = nil
	inner.user = &zitadel.ValidateTokenUser{ID: &id}
	user, err := validator.ValidateToken(context.Background(), "token")
	assert.NoError(t, err)
	assert.Equal(t, id, *user.ID)

	var count int64
	db.Model(&models.AuthUser{}).Count(&count)
	assert.Equal(t, int64(0), count)
}
