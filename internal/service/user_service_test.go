package service_test

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"strings"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newTestUserService(store db.Store) service.UserService {
	tokenMaker, err := token.NewPasetoMaker(util.RandomString(32))
	if err != nil {
		panic(err)
	}

	config := util.Config{AccessTokenDuration: time.Minute, RefreshTokenDuration: time.Hour}
	return service.NewUserService(store, tokenMaker, config)
}

func TestLoginUserRejectsBannedUser(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	password := util.RandomString(8)
	hashedPassword, err := util.HashPassword(password)
	require.NoError(t, err)

	user := db.User{
		ID:             1,
		Email:          util.RandomEmail(),
		HashedPassword: hashedPassword,
		Status:         "BANNED",
	}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)

	tokenMaker, err := token.NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)

	config := util.Config{AccessTokenDuration: time.Minute, RefreshTokenDuration: time.Hour}
	userService := service.NewUserService(store, tokenMaker, config)

	_, err = userService.LoginUser(context.Background(), dto.LoginUserRequest{
		Email:    user.Email,
		Password: password,
	}, "test-agent", "127.0.0.1")

	require.ErrorIs(t, err, service.ErrUserBanned)
}

func TestLoginUserAllowsActiveUser(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	password := util.RandomString(8)
	hashedPassword, err := util.HashPassword(password)
	require.NoError(t, err)

	user := db.User{
		ID:             1,
		Email:          util.RandomEmail(),
		HashedPassword: hashedPassword,
		Status:         "ACTIVE",
	}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Return(db.Session{}, nil)

	tokenMaker, err := token.NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)

	config := util.Config{AccessTokenDuration: time.Minute, RefreshTokenDuration: time.Hour}
	userService := service.NewUserService(store, tokenMaker, config)

	rsp, err := userService.LoginUser(context.Background(), dto.LoginUserRequest{
		Email:    user.Email,
		Password: password,
	}, "test-agent", "127.0.0.1")

	require.NoError(t, err)
	require.NotNil(t, rsp)
}

func TestLoginUserRejectsDeletedUser(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	password := util.RandomString(8)
	hashedPassword, err := util.HashPassword(password)
	require.NoError(t, err)

	user := db.User{
		ID:             1,
		Email:          util.RandomEmail(),
		HashedPassword: hashedPassword,
		Status:         "DELETED",
	}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)

	userService := newTestUserService(store)

	_, err = userService.LoginUser(context.Background(), dto.LoginUserRequest{
		Email:    user.Email,
		Password: password,
	}, "test-agent", "127.0.0.1")

	require.Error(t, err)
	require.NotErrorIs(t, err, service.ErrUserBanned)
}

func TestLoginUserRecordsDeviceInfo(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	password := util.RandomString(8)
	hashedPassword, err := util.HashPassword(password)
	require.NoError(t, err)

	user := db.User{
		ID:             1,
		Uuid:           uuid.New(),
		Email:          util.RandomEmail(),
		HashedPassword: hashedPassword,
		Status:         "ACTIVE",
	}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Return(db.Session{}, nil)
	store.EXPECT().
		UpdateUserDeviceInfo(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, arg db.UpdateUserDeviceInfoParams) {
			require.Equal(t, user.Uuid, arg.Uuid)
			require.Equal(t, "iPhone 15", arg.LastDeviceModel.String)
			require.Equal(t, "ios", arg.LastPlatform.String)
		}).
		Return(user, nil)

	userService := newTestUserService(store)

	_, err = userService.LoginUser(context.Background(), dto.LoginUserRequest{
		Email:       user.Email,
		Password:    password,
		DeviceModel: "iPhone 15",
		Platform:    "ios",
		OsVersion:   "17.0",
		AppVersion:  "1.2.0",
	}, "test-agent", "127.0.0.1")

	require.NoError(t, err)
}

func TestChangePasswordRejectsWrongCurrentPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashedPassword, err := util.HashPassword("correct-password")
	require.NoError(t, err)

	user := db.User{ID: 1, Uuid: uuid.New(), HashedPassword: hashedPassword}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)

	userService := newTestUserService(store)

	err = userService.ChangePassword(context.Background(), user.Uuid, uuid.New(), "wrong-password", "new-password")
	require.ErrorIs(t, err, service.ErrCurrentPasswordIncorrect)
}

func TestChangePasswordSucceedsAndPersistsNewHash(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashedPassword, err := util.HashPassword("correct-password")
	require.NoError(t, err)

	user := db.User{ID: 1, Uuid: uuid.New(), HashedPassword: hashedPassword}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().
		UpdateUserPassword(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, arg db.UpdateUserPasswordParams) {
			require.Equal(t, user.Uuid, arg.Uuid)
			require.NoError(t, util.CheckPassword("new-password", arg.HashedPassword))
		}).
		Return(user, nil)
	// Every other session is closed; the one making the change survives.
	currentSession := uuid.New()
	store.EXPECT().
		BlockOtherSessionsForUser(gomock.Any(), db.BlockOtherSessionsForUserParams{UserID: user.ID, ID: currentSession}).
		Return(nil)

	userService := newTestUserService(store)

	err = userService.ChangePassword(context.Background(), user.Uuid, currentSession, "correct-password", "new-password")
	require.NoError(t, err)
}

func TestDeleteAccountSetsDeletedAndRevokesSessions(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashedPassword, err := util.HashPassword("correct-password")
	require.NoError(t, err)

	user := db.User{ID: 1, Uuid: uuid.New(), HashedPassword: hashedPassword}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)
	expectNoDevicesToRelease(store, user.ID)
	store.EXPECT().SoftDeleteUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().BlockAllSessionsForUser(gomock.Any(), user.ID).Return(nil)

	userService := newTestUserService(store)

	err = userService.DeleteAccount(context.Background(), user.Uuid, "correct-password")
	require.NoError(t, err)
}

func TestDeleteAccountRejectsWrongPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashedPassword, err := util.HashPassword("correct-password")
	require.NoError(t, err)

	user := db.User{ID: 1, Uuid: uuid.New(), HashedPassword: hashedPassword}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)

	userService := newTestUserService(store)

	err = userService.DeleteAccount(context.Background(), user.Uuid, "wrong-password")
	require.ErrorIs(t, err, service.ErrCurrentPasswordIncorrect)
}

func TestVerifyEmailValidToken(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().
		VerifyUserEmailByToken(gomock.Any(), gomock.Any()).
		Return(db.User{ID: 1}, nil)

	userService := newTestUserService(store)

	err := userService.VerifyEmail(context.Background(), "some-raw-token")
	require.NoError(t, err)
}

func TestVerifyEmailExpiredOrUnknownToken(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().
		VerifyUserEmailByToken(gomock.Any(), gomock.Any()).
		Return(db.User{}, sql.ErrNoRows)

	userService := newTestUserService(store)

	err := userService.VerifyEmail(context.Background(), "some-raw-token")
	require.ErrorIs(t, err, service.ErrInvalidOrExpiredToken)
}

func TestRequestPasswordResetIsSilentWhenEmailDoesNotExist(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), "nobody@example.com").Return(db.User{}, sql.ErrNoRows)

	userService := newTestUserService(store)

	err := userService.RequestPasswordReset(context.Background(), "nobody@example.com", "", "127.0.0.1")
	require.NoError(t, err)
}

func TestRequestPasswordResetCreatesTokenWhenEmailExists(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 1, Uuid: uuid.New(), Email: util.RandomEmail()}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().GetLatestPasswordResetRequest(gomock.Any(), user.ID).Return(time.Time{}, sql.ErrNoRows)
	store.EXPECT().
		CreatePasswordResetToken(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, arg db.CreatePasswordResetTokenParams) {
			require.Equal(t, user.ID, arg.UserID)
			require.NotEmpty(t, arg.TokenHash)
		}).
		Return(db.PasswordResetToken{}, nil)

	userService := newTestUserService(store)

	err := userService.RequestPasswordReset(context.Background(), user.Email, "", "127.0.0.1")
	require.NoError(t, err)
}

func TestRequestPasswordResetIsThrottledPerAccount(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 7, Uuid: uuid.New(), Email: util.RandomEmail()}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().GetLatestPasswordResetRequest(gomock.Any(), user.ID).Return(time.Now().Add(-30*time.Second), nil)
	store.EXPECT().CreatePasswordResetToken(gomock.Any(), gomock.Any()).Times(0)

	userService := newTestUserService(store)

	// Same answer as a real send, so the caller can't tell it was throttled.
	err := userService.RequestPasswordReset(context.Background(), user.Email, "", "10.0.0.1")
	require.NoError(t, err)
}

func TestRequestPasswordResetSendsAgainAfterInterval(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 8, Uuid: uuid.New(), Email: util.RandomEmail()}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().GetLatestPasswordResetRequest(gomock.Any(), user.ID).Return(time.Now().Add(-3*time.Minute), nil)
	store.EXPECT().CreatePasswordResetToken(gomock.Any(), gomock.Any()).Times(1).Return(db.PasswordResetToken{}, nil)

	userService := newTestUserService(store)

	err := userService.RequestPasswordReset(context.Background(), user.Email, "", "10.0.0.1")
	require.NoError(t, err)
}

func TestRequestPasswordResetFromAppWorksWithCaptchaConfigured(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 9, Uuid: uuid.New(), Email: util.RandomEmail()}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUserByEmail(gomock.Any(), user.Email).Return(user, nil)
	store.EXPECT().GetLatestPasswordResetRequest(gomock.Any(), user.ID).Return(time.Time{}, sql.ErrNoRows)
	store.EXPECT().CreatePasswordResetToken(gomock.Any(), gomock.Any()).Times(1).Return(db.PasswordResetToken{}, nil)

	tokenMaker, err := token.NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)
	config := util.Config{AccessTokenDuration: time.Minute, RefreshTokenDuration: time.Hour, TurnstileSecretKey: "configured"}
	userService := service.NewUserService(store, tokenMaker, config)

	// The app sends no captcha token; the request must still go through.
	err = userService.RequestPasswordReset(context.Background(), user.Email, "", "10.0.0.1")
	require.NoError(t, err)
}

func TestConfirmPasswordResetRequiresCaptchaWhenConfigured(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().ConsumePasswordResetToken(gomock.Any(), gomock.Any()).Times(0)

	tokenMaker, err := token.NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)
	config := util.Config{AccessTokenDuration: time.Minute, RefreshTokenDuration: time.Hour, TurnstileSecretKey: "configured"}
	userService := service.NewUserService(store, tokenMaker, config)

	err = userService.ConfirmPasswordReset(context.Background(), "raw-token", "NovaSenha123", "", "10.0.0.1")
	require.ErrorIs(t, err, service.ErrInvalidOrExpiredToken)
}

func TestConfirmPasswordResetRejectsInvalidToken(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().
		ConsumePasswordResetToken(gomock.Any(), gomock.Any()).
		Return(db.PasswordResetToken{}, sql.ErrNoRows)

	userService := newTestUserService(store)

	err := userService.ConfirmPasswordReset(context.Background(), "bad-token", "new-password", "", "127.0.0.1")
	require.ErrorIs(t, err, service.ErrInvalidOrExpiredToken)
}

func TestConfirmPasswordResetUpdatesPasswordAndRevokesSessions(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 1, Uuid: uuid.New(), Email: util.RandomEmail()}
	resetToken := db.PasswordResetToken{ID: 10, UserID: user.ID}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().ConsumePasswordResetToken(gomock.Any(), gomock.Any()).Return(resetToken, nil)
	store.EXPECT().GetUserByID(gomock.Any(), user.ID).Return(user, nil)
	store.EXPECT().
		UpdateUserPassword(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, arg db.UpdateUserPasswordParams) {
			require.Equal(t, user.Uuid, arg.Uuid)
			require.NoError(t, util.CheckPassword("new-password", arg.HashedPassword))
		}).
		Return(user, nil)
	store.EXPECT().InvalidatePasswordResetTokensForUser(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().BlockAllSessionsForUser(gomock.Any(), user.ID).Return(nil)

	userService := newTestUserService(store)

	err := userService.ConfirmPasswordReset(context.Background(), "raw-token", "new-password", "", "127.0.0.1")
	require.NoError(t, err)
}

func signupRequest() dto.CreateUserRequest {
	return dto.CreateUserRequest{Username: "ana", FullName: "Ana", Email: "Ana@Example.com", Password: "uma-senha-boa"}
}

// An address already in use is reported with a typed error the handler
// answers like a success; nothing else about the account is touched.
func TestCreateUserReportsExistingEmailWithoutTouchingTheAccount(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().CreateUser(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, arg db.CreateUserParams) (db.User, error) {
			require.Equal(t, "ana@example.com", arg.Email, "emails are compared normalized")
			return db.User{}, &pq.Error{Code: "23505", Constraint: "users_email_key"}
		})
	store.EXPECT().SetEmailVerificationToken(gomock.Any(), gomock.Any()).Times(0)

	_, err := newTestUserService(store).CreateUser(context.Background(), signupRequest())
	require.ErrorIs(t, err, service.ErrEmailAlreadyRegistered)
}

func TestCreateUserDoesNotHideOtherDatabaseErrors(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(db.User{}, sql.ErrConnDone)

	_, err := newTestUserService(store).CreateUser(context.Background(), signupRequest())
	require.ErrorIs(t, err, sql.ErrConnDone)
	require.NotErrorIs(t, err, service.ErrEmailAlreadyRegistered)
}

func TestNewPasswordsMustRespectThePolicyEverywhere(t *testing.T) {
	weak := []string{"1234567", strings.Repeat("a", 73)}

	t.Run("signup", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		store := mockdb.NewMockStore(ctrl) // no calls expected
		mockdb.ExpectTx(store)
		for _, pw := range weak {
			req := signupRequest()
			req.Password = pw
			_, err := newTestUserService(store).CreateUser(context.Background(), req)
			require.Error(t, err, pw)
		}
	})

	t.Run("change password", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		hashed, err := util.HashPassword("senha-atual-ok")
		require.NoError(t, err)
		user := db.User{ID: 1, Uuid: uuid.New(), HashedPassword: hashed}
		store := mockdb.NewMockStore(ctrl)
		mockdb.ExpectTx(store)
		store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil).Times(len(weak))
		store.EXPECT().UpdateUserPassword(gomock.Any(), gomock.Any()).Times(0)
		for _, pw := range weak {
			err := newTestUserService(store).ChangePassword(context.Background(), user.Uuid, uuid.New(), "senha-atual-ok", pw)
			require.Error(t, err, pw)
			require.NotErrorIs(t, err, service.ErrCurrentPasswordIncorrect)
		}
	})

	// A rejected password must not burn the reset link.
	t.Run("password reset keeps the link usable", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		store := mockdb.NewMockStore(ctrl)
		mockdb.ExpectTx(store)
		store.EXPECT().ConsumePasswordResetToken(gomock.Any(), gomock.Any()).Times(0)
		for _, pw := range weak {
			err := newTestUserService(store).ConfirmPasswordReset(context.Background(), "raw-token", pw, "", "10.0.0.1")
			require.Error(t, err, pw)
		}
	})
}

// A password reset that can't close the account's sessions is not a
// password reset: it used to be logged and reported as a success.
func TestConfirmPasswordResetFailsWhenSessionsCannotBeRevoked(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	user := db.User{ID: 3, Uuid: uuid.New()}
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().ConsumePasswordResetToken(gomock.Any(), gomock.Any()).Return(db.PasswordResetToken{UserID: user.ID}, nil)
	store.EXPECT().GetUserByID(gomock.Any(), user.ID).Return(user, nil)
	store.EXPECT().UpdateUserPassword(gomock.Any(), gomock.Any()).Return(user, nil)
	store.EXPECT().InvalidatePasswordResetTokensForUser(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().BlockAllSessionsForUser(gomock.Any(), user.ID).Return(sql.ErrConnDone)

	err := newTestUserService(store).ConfirmPasswordReset(context.Background(), "raw-token", "uma-senha-nova-boa", "", "10.0.0.1")
	require.ErrorIs(t, err, sql.ErrConnDone)
}

func TestDeleteAccountFailsWhenSessionsCannotBeRevoked(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashed, err := util.HashPassword("senha-atual-ok")
	require.NoError(t, err)
	user := db.User{ID: 4, Uuid: uuid.New(), HashedPassword: hashed}
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)
	expectNoDevicesToRelease(store, user.ID)
	store.EXPECT().SoftDeleteUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().BlockAllSessionsForUser(gomock.Any(), user.ID).Return(sql.ErrConnDone)

	err = newTestUserService(store).DeleteAccount(context.Background(), user.Uuid, "senha-atual-ok")
	require.ErrorIs(t, err, sql.ErrConnDone)
}

func expectNoDevicesToRelease(store *mockdb.MockStore, userID int64) {
	store.EXPECT().ListControllerDeviceUuidsByUser(gomock.Any(), sql.NullInt64{Int64: userID, Valid: true}).Return(nil, nil)
	store.EXPECT().DeleteMembershipsForUser(gomock.Any(), userID).Return(nil)
	store.EXPECT().DeleteWhatsappContact(gomock.Any(), userID).Return(nil)
	store.EXPECT().DeletePushTokensForUser(gomock.Any(), userID).Return(nil)
	store.EXPECT().DeleteOAuthIdentitiesForUser(gomock.Any(), userID).Return(nil)
}

// Deleting the account releases the controllers, so they can be added to
// another account, and revokes their broker logins.
func TestDeleteAccountReleasesControllers(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashed, err := util.HashPassword("senha-atual-ok")
	require.NoError(t, err)
	user := db.User{ID: 5, Uuid: uuid.New(), HashedPassword: hashed}
	controller := db.ControllerDevice{ID: 30, Uuid: uuid.New(), ControllerDeviceUid: "AABBCCDDEE01"}
	sensor := db.DetachDevicesFromControllerRow{ID: 31, DeviceUid: "AABBCCDDEE02"}
	ctrlID := sql.NullInt64{Int64: controller.ID, Valid: true}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().ListControllerDeviceUuidsByUser(gomock.Any(), gomock.Any()).Return([]uuid.UUID{controller.Uuid}, nil)
	store.EXPECT().UnlinkControllerDeviceFromUser(gomock.Any(), db.UnlinkControllerDeviceFromUserParams{
		Uuid: controller.Uuid, UserID: sql.NullInt64{Int64: user.ID, Valid: true},
	}).Return(controller, nil)
	store.EXPECT().ExistsActiveIrrigationForController(gomock.Any(), ctrlID).Return(false, nil)
	store.EXPECT().DeleteIrrigationSchedulesForController(gomock.Any(), ctrlID).Return(nil)
	store.EXPECT().DeleteIrrigationPreferencesForController(gomock.Any(), ctrlID).Return(nil)
	store.EXPECT().DeleteControllerInvitesForController(gomock.Any(), ctrlID.Int64).Return(nil)
	store.EXPECT().DeleteControllerMembersForController(gomock.Any(), ctrlID.Int64).Return(nil)
	store.EXPECT().DetachDevicesFromController(gomock.Any(), ctrlID).Return([]db.DetachDevicesFromControllerRow{sensor}, nil)
	store.EXPECT().DeleteMqttDeviceCredential(gomock.Any(), gomock.Any()).Return(nil).Times(2)
	store.EXPECT().DeleteMembershipsForUser(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().DeleteWhatsappContact(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().DeletePushTokensForUser(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().DeleteOAuthIdentitiesForUser(gomock.Any(), user.ID).Return(nil)
	store.EXPECT().SoftDeleteUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().BlockAllSessionsForUser(gomock.Any(), user.ID).Return(nil)

	err = newTestUserService(store).DeleteAccount(context.Background(), user.Uuid, "senha-atual-ok")
	require.NoError(t, err)
}

// With a valve open the account is not deleted: afterwards nobody could
// close it from the app.
func TestDeleteAccountRefusedWhileIrrigating(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	hashed, err := util.HashPassword("senha-atual-ok")
	require.NoError(t, err)
	user := db.User{ID: 6, Uuid: uuid.New(), HashedPassword: hashed}
	controller := db.ControllerDevice{ID: 40, Uuid: uuid.New()}

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	store.EXPECT().GetUser(gomock.Any(), user.Uuid).Return(user, nil)
	store.EXPECT().ListControllerDeviceUuidsByUser(gomock.Any(), gomock.Any()).Return([]uuid.UUID{controller.Uuid}, nil)
	store.EXPECT().UnlinkControllerDeviceFromUser(gomock.Any(), gomock.Any()).Return(controller, nil)
	store.EXPECT().ExistsActiveIrrigationForController(gomock.Any(), gomock.Any()).Return(true, nil)

	err = newTestUserService(store).DeleteAccount(context.Background(), user.Uuid, "senha-atual-ok")
	require.ErrorIs(t, err, service.ErrStopIrrigationFirst)
}
