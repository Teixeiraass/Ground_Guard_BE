package service

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/mailer"
	"github.com/Teixeiraass/ground_guard_be/internal/session"
	"github.com/Teixeiraass/ground_guard_be/mqtt/dynsec"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
)

const (
	userStatusActive  = "ACTIVE"
	userStatusBanned  = "BANNED"
	userStatusDeleted = "DELETED"

	emailVerificationTokenTTL = 24 * time.Hour
	passwordResetTokenTTL     = 1 * time.Hour
	// Mínimo entre dois emails de redefinição para a mesma conta.
	passwordResetResendInterval = 2 * time.Minute
)

var (
	ErrUserBanned               = errors.New("user is banned")
	ErrCurrentPasswordIncorrect = errors.New("current password is incorrect")
	ErrInvalidOrExpiredToken    = errors.New("invalid or expired token")
	// ErrEmailAlreadyRegistered is never shown to the caller as such.
	ErrEmailAlreadyRegistered = errors.New("email already registered")
)

type UserService interface {
	CreateUser(ctx context.Context, req dto.CreateUserRequest) (*db.User, error)
	GetUser(ctx context.Context, userUUID uuid.UUID) (*db.User, error)
	LoginUser(ctx context.Context, req dto.LoginUserRequest, userAgent string, clientIp string) (*dto.LoginUserResponse, error)
	RenewAccessToken(ctx context.Context, req dto.RenewAccessTokenRequest, userAgent, clientIP string) (*dto.RenewAccessTokenResponse, error)
	LogoutUser(ctx context.Context, sessionID uuid.UUID, userID int64) error
	UpdateUserName(ctx context.Context, userUUID uuid.UUID, fullName string) (*db.User, error)
	UpdateProfileImage(ctx context.Context, userUUID uuid.UUID, imageData []byte, username string) (*db.User, error)
	ListUsers(ctx context.Context, search string, limit, offset int32) ([]db.User, error)
	BanUser(ctx context.Context, userUUID uuid.UUID, reason string) (*db.User, error)
	UnbanUser(ctx context.Context, userUUID uuid.UUID) (*db.User, error)
	ChangePassword(ctx context.Context, userUUID, currentSessionID uuid.UUID, currentPassword, newPassword string) error
	DeleteAccount(ctx context.Context, userUUID uuid.UUID, password string) error
	VerifyEmail(ctx context.Context, rawToken string) error
	ResendVerificationEmail(ctx context.Context, userUUID uuid.UUID) error
	RequestPasswordReset(ctx context.Context, email, turnstileToken, clientIP string) error
	ConfirmPasswordReset(ctx context.Context, rawToken, newPassword, turnstileToken, clientIP string) error
}

type userService struct {
	store    db.Store
	sessions *session.Manager
	config   util.Config
	mailer   *mailer.Mailer
	creds    dynsec.CredentialManager
}

// NewUserService builds the service. creds revokes the broker accounts of
// the devices released when an account is deleted; without it (tests) that
// step is a no-op.
func NewUserService(store db.Store, tokenMaker token.Maker, config util.Config, creds ...dynsec.CredentialManager) UserService {
	var manager dynsec.CredentialManager = dynsec.Noop{}
	if len(creds) > 0 && creds[0] != nil {
		manager = creds[0]
	}
	return &userService{
		store:    store,
		sessions: session.NewManager(store, tokenMaker, config),
		config:   config,
		mailer:   mailer.NewMailer(config),
		creds:    manager,
	}
}

// CreateUser registers an account. When the email already has one it
// returns ErrEmailAlreadyRegistered, which the handler answers exactly like
// a success: whoever is asking must not learn which emails have accounts.
// The owner of the address is told by email instead.
func (s *userService) CreateUser(ctx context.Context, req dto.CreateUserRequest) (*db.User, error) {
	if err := util.ValidatePassword(req.Password); err != nil {
		return nil, err
	}

	// Hashed before the insert on purpose: both outcomes pay the same
	// bcrypt cost, so response time doesn't tell them apart either.
	hashPassword, err := util.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	email := NormalizeEmail(req.Email)
	user, err := s.store.CreateUser(ctx, db.CreateUserParams{
		Username:       req.Username,
		HashedPassword: hashPassword,
		FullName:       req.FullName,
		Email:          email,
	})
	if err != nil {
		if _, unique := util.UniqueViolation(err); unique {
			s.sendInBackground("account-exists", email, func() error {
				return s.mailer.SendAccountExistsEmail(email)
			})
			return nil, ErrEmailAlreadyRegistered
		}
		return nil, err
	}

	// The account exists whether or not the email goes out: the user can
	// ask for another one from the profile screen.
	s.sendInBackground("verification", user.Email, func() error {
		return s.sendEmailVerification(context.WithoutCancel(ctx), user)
	})

	return &user, nil
}

// sendInBackground keeps SMTP out of the request: a slow or failing mail
// server must neither delay the answer nor change it, since timing and
// errors would reveal whether an address has an account.
func (s *userService) sendInBackground(kind, to string, send func() error) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[user_service] panic sending %s email: %v", kind, r)
			}
		}()
		if err := send(); err != nil {
			log.Printf("[user_service] could not send %s email to %s: %v", kind, to, err)
		}
	}()
}

// sendEmailVerification gera um novo token de verificação, grava hasheado no
// usuário e envia o email com o link de confirmação.
func (s *userService) sendEmailVerification(ctx context.Context, user db.User) error {
	rawToken, err := util.GenerateQRToken(32)
	if err != nil {
		return err
	}

	_, err = s.store.SetEmailVerificationToken(ctx, db.SetEmailVerificationTokenParams{
		Uuid: user.Uuid,
		EmailVerificationToken: sql.NullString{
			String: util.HashToken(rawToken),
			Valid:  true,
		},
		EmailVerificationExpiresAt: sql.NullTime{
			Time:  time.Now().Add(emailVerificationTokenTTL),
			Valid: true,
		},
	})
	if err != nil {
		return err
	}

	link := s.config.AppBaseURL + "/api/v1/verify-email?token=" + rawToken
	return s.mailer.SendVerificationEmail(user.Email, link)
}

func (s *userService) GetUser(ctx context.Context, userUUID uuid.UUID) (*db.User, error) {
	user, err := s.store.GetUser(ctx, userUUID)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// NormalizeEmail makes email lookups case-insensitive and trims spaces.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

// burnPasswordCheck spends the same bcrypt time as a real check, so response
// timing doesn't reveal whether an email is registered.
func burnPasswordCheck(password string) {
	dummyHashOnce.Do(func() {
		dummyHash, _ = util.HashPassword("ground-guard-timing-equalizer")
	})
	_ = util.CheckPassword(password, dummyHash)
}

func (s *userService) LoginUser(ctx context.Context, req dto.LoginUserRequest, userAgent string, clientIp string) (*dto.LoginUserResponse, error) {
	user, err := s.store.GetUserByEmail(ctx, NormalizeEmail(req.Email))
	if errors.Is(err, sql.ErrNoRows) {
		burnPasswordCheck(req.Password)
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}

	err = util.CheckPassword(req.Password, user.HashedPassword)
	if err != nil {
		return nil, ErrUnauthorized
	}

	if user.Status != userStatusActive {
		if user.Status == userStatusBanned {
			return nil, ErrUserBanned
		}
		return nil, ErrUnauthorized
	}

	tokens, err := s.sessions.Issue(ctx, user, userAgent, clientIp)
	if err != nil {
		return nil, err
	}

	s.updateDeviceInfo(ctx, user.Uuid, req.DeviceModel, req.Platform, req.OsVersion, req.AppVersion)

	return &dto.LoginUserResponse{
		SessionID:             tokens.SessionID,
		AccessToken:           tokens.AccessToken,
		AccessTokenExpiresAt:  tokens.AccessTokenExpiresAt,
		RefreshToken:          tokens.RefreshToken,
		RefreshTokenExpiresAt: tokens.RefreshTokenExpiresAt,
		User:                  dto.NewUserResponse(user),
	}, nil
}

// updateDeviceInfo grava o último modelo/plataforma/versão de SO/versão do app
// usados pelo usuário. Best-effort: nunca falha o login por isso, e não grava
// nada se o app não enviou nenhum campo (apps antigos, ou chamadas de teste).
func (s *userService) updateDeviceInfo(ctx context.Context, userUUID uuid.UUID, deviceModel, platform, osVersion, appVersion string) {
	if deviceModel == "" && platform == "" && osVersion == "" && appVersion == "" {
		return
	}

	_, err := s.store.UpdateUserDeviceInfo(ctx, db.UpdateUserDeviceInfoParams{
		Uuid:            userUUID,
		LastDeviceModel: sql.NullString{String: deviceModel, Valid: deviceModel != ""},
		LastPlatform:    sql.NullString{String: platform, Valid: platform != ""},
		LastOsVersion:   sql.NullString{String: osVersion, Valid: osVersion != ""},
		LastAppVersion:  sql.NullString{String: appVersion, Valid: appVersion != ""},
	})
	if err != nil {
		log.Printf("[user_service] falha ao gravar device info do usuário %s: %v", userUUID, err)
	}
}

// RenewAccessToken spends the refresh token and returns a new pair. Every
// failure is session.ErrUnauthorized.
func (s *userService) RenewAccessToken(ctx context.Context, req dto.RenewAccessTokenRequest, userAgent, clientIP string) (*dto.RenewAccessTokenResponse, error) {
	tokens, err := s.sessions.Renew(ctx, req.RefreshToken, userAgent, clientIP)
	if err != nil {
		return nil, err
	}

	return &dto.RenewAccessTokenResponse{
		SessionID:             tokens.SessionID,
		AccessToken:           tokens.AccessToken,
		AccessTokenExpiresAt:  tokens.AccessTokenExpiresAt,
		RefreshToken:          tokens.RefreshToken,
		RefreshTokenExpiresAt: tokens.RefreshTokenExpiresAt,
	}, nil
}

func (s *userService) LogoutUser(ctx context.Context, sessionID uuid.UUID, userID int64) error {
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}

	if session.UserID != userID {
		return ErrInvalidSession
	}

	return s.store.BlockSession(ctx, sessionID)
}

func (s *userService) UpdateUserName(ctx context.Context, userUUID uuid.UUID, fullName string) (*db.User, error) {
	arg := db.UpdateUserNameParams{
		Uuid:     userUUID,
		FullName: fullName,
	}
	user, err := s.store.UpdateUserName(ctx, arg)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *userService) UpdateProfileImage(ctx context.Context, userUUID uuid.UUID, imageData []byte, username string) (*db.User, error) {
	imagePath, err := util.SaveUserImage(imageData, username)
	if err != nil {
		return nil, err
	}

	arg := db.UpdateUserProfileImageParams{
		Uuid: userUUID,
		ProfileImage: sql.NullString{
			String: imagePath,
			Valid:  true,
		},
	}

	user, err := s.store.UpdateUserProfileImage(ctx, arg)
	if err != nil {
		return nil, err
	}

	return &user, nil
}

func (s *userService) ListUsers(ctx context.Context, search string, limit, offset int32) ([]db.User, error) {
	return s.store.ListUsers(ctx, db.ListUsersParams{
		Search:     search,
		PageLimit:  limit,
		PageOffset: offset,
	})
}

func (s *userService) BanUser(ctx context.Context, userUUID uuid.UUID, reason string) (*db.User, error) {
	user, err := s.store.BanUser(ctx, db.BanUserParams{
		Uuid: userUUID,
		BanReason: sql.NullString{
			String: reason,
			Valid:  reason != "",
		},
	})
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (s *userService) UnbanUser(ctx context.Context, userUUID uuid.UUID) (*db.User, error) {
	user, err := s.store.UnbanUser(ctx, userUUID)
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// ChangePassword also closes every other session of the account: whoever
// else was logged in (a stolen refresh token included) has to authenticate
// with the new password. The session making the change stays open.
func (s *userService) ChangePassword(ctx context.Context, userUUID, currentSessionID uuid.UUID, currentPassword, newPassword string) error {
	user, err := s.store.GetUser(ctx, userUUID)
	if err != nil {
		return err
	}

	if err := util.CheckPassword(currentPassword, user.HashedPassword); err != nil {
		return ErrCurrentPasswordIncorrect
	}
	if err := util.ValidatePassword(newPassword); err != nil {
		return err
	}

	hashedPassword, err := util.HashPassword(newPassword)
	if err != nil {
		return err
	}

	// One transaction: the new password and the closing of the other
	// sessions take effect together, or the password doesn't change.
	return s.store.ExecTx(ctx, func(q db.Querier) error {
		if _, err := q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{
			Uuid:           userUUID,
			HashedPassword: hashedPassword,
		}); err != nil {
			return err
		}
		return q.BlockOtherSessionsForUser(ctx, db.BlockOtherSessionsForUserParams{
			UserID: user.ID,
			ID:     currentSessionID,
		})
	})
}

func (s *userService) DeleteAccount(ctx context.Context, userUUID uuid.UUID, password string) error {
	user, err := s.store.GetUser(ctx, userUUID)
	if err != nil {
		return err
	}

	if err := util.CheckPassword(password, user.HashedPassword); err != nil {
		return ErrCurrentPasswordIncorrect
	}

	// All in one transaction: a deleted account with live sessions would
	// still be usable, and devices left on it could never be added to
	// another account. If any controller is irrigating nothing is deleted
	// (ErrStopIrrigationFirst), since afterwards the valve could no longer
	// be closed from the app.
	return s.store.ExecTx(ctx, func(q db.Querier) error {
		controllers, err := q.ListControllerDeviceUuidsByUser(ctx, sql.NullInt64{Int64: user.ID, Valid: true})
		if err != nil {
			return err
		}
		for _, controllerUUID := range controllers {
			if _, err := releaseController(ctx, q, s.creds, controllerUUID, user.ID); err != nil {
				return err
			}
		}
		// Properties shared with the user stay with their owners.
		if err := q.DeleteMembershipsForUser(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteWhatsappContact(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeletePushTokensForUser(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteOAuthIdentitiesForUser(ctx, user.ID); err != nil {
			return err
		}
		if _, err := q.SoftDeleteUser(ctx, userUUID); err != nil {
			return err
		}
		return q.BlockAllSessionsForUser(ctx, user.ID)
	})
}

func (s *userService) VerifyEmail(ctx context.Context, rawToken string) error {
	_, err := s.store.VerifyUserEmailByToken(ctx, sql.NullString{
		String: util.HashToken(rawToken),
		Valid:  true,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidOrExpiredToken
	}
	return err
}

func (s *userService) ResendVerificationEmail(ctx context.Context, userUUID uuid.UUID) error {
	user, err := s.store.GetUser(ctx, userUUID)
	if err != nil {
		return err
	}

	if user.EmailVerified {
		return nil
	}

	return s.sendEmailVerification(ctx, user)
}

// RequestPasswordReset sempre retorna nil quando o email não existe, pra não
// revelar pra quem está pedindo se aquele email tem conta ou não (mesmo
// raciocínio já usado no login, que responde igual pra email e senha errados).
//
// O captcha é exigido onde a senha é trocada de fato (a página web, em
// ConfirmPasswordReset). O pedido vem do app, que não renderiza o Turnstile,
// então aqui ele só é validado se vier. O abuso possível neste ponto é
// encher a caixa de alguém de emails; isso é contido pelo rate limit por IP
// da rota e pelo intervalo mínimo por conta abaixo, que vale para qualquer
// IP.
func (s *userService) RequestPasswordReset(ctx context.Context, email, turnstileToken, clientIP string) error {
	if turnstileToken != "" {
		ok, err := util.VerifyTurnstile(ctx, s.config.TurnstileSecretKey, turnstileToken, clientIP)
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidOrExpiredToken
		}
	}

	user, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}

	// Silencioso de propósito: responder diferente revelaria que a conta existe.
	last, err := s.store.GetLatestPasswordResetRequest(ctx, user.ID)
	switch {
	case err == nil && time.Since(last) < passwordResetResendInterval:
		return nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	}

	rawToken, err := util.GenerateQRToken(32)
	if err != nil {
		return err
	}

	_, err = s.store.CreatePasswordResetToken(ctx, db.CreatePasswordResetTokenParams{
		UserID:    user.ID,
		TokenHash: util.HashToken(rawToken),
		ExpiresAt: time.Now().Add(passwordResetTokenTTL),
	})
	if err != nil {
		return err
	}

	link := s.config.AppBaseURL + "/api/v1/reset-password?token=" + rawToken
	s.sendInBackground("password-reset", user.Email, func() error {
		return s.mailer.SendPasswordResetEmail(user.Email, link)
	})
	return nil
}

func (s *userService) ConfirmPasswordReset(ctx context.Context, rawToken, newPassword, turnstileToken, clientIP string) error {
	// Checked before the token is consumed: a rejected password must not
	// burn the user's reset link.
	if err := util.ValidatePassword(newPassword); err != nil {
		return err
	}
	ok, err := util.VerifyTurnstile(ctx, s.config.TurnstileSecretKey, turnstileToken, clientIP)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInvalidOrExpiredToken
	}

	// Hashed outside the transaction: bcrypt is slow on purpose and must
	// not hold a database transaction open.
	hashedPassword, err := util.HashPassword(newPassword)
	if err != nil {
		return err
	}

	// All or nothing. If any step fails the link is not spent, the
	// password is unchanged and no session is touched; if it succeeds,
	// every other link and every session of the account are gone with it.
	return s.store.ExecTx(ctx, func(q db.Querier) error {
		resetToken, err := q.ConsumePasswordResetToken(ctx, util.HashToken(rawToken))
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInvalidOrExpiredToken
			}
			return err
		}
		user, err := q.GetUserByID(ctx, resetToken.UserID)
		if err != nil {
			return err
		}
		if _, err := q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{
			Uuid:           user.Uuid,
			HashedPassword: hashedPassword,
		}); err != nil {
			return err
		}
		if err := q.InvalidatePasswordResetTokensForUser(ctx, user.ID); err != nil {
			return err
		}
		return q.BlockAllSessionsForUser(ctx, user.ID)
	})
}
