package middleware

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/gin-gonic/gin"
)

const (
	AuthorizationHeaderKey  = "authorization"
	AuthorizationTypeBearer = "bearer"
	AuthorizationPayloadKey = "authorization_payload"
	CurrentUserKey          = "current_user"

	UserStatusActive  = "ACTIVE"
	UserStatusBanned  = "BANNED"
	UserStatusDeleted = "DELETED"
)

func Auth(tokenMaker token.Maker, store db.Store) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		authorizationHeader := ctx.GetHeader(AuthorizationHeaderKey)
		if len(authorizationHeader) == 0 {
			err := errors.New("authorization header is not provided")
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse(err))
			return
		}
		fields := strings.Fields(authorizationHeader)
		if len(fields) < 2 {
			err := errors.New("invalid authorization header format")
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse(err))
			return
		}

		authorizationType := strings.ToLower(fields[0])
		if authorizationType != AuthorizationTypeBearer {
			err := fmt.Errorf("unsupported authorization type %s", authorizationType)
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse(err))
			return
		}

		// Only access tokens open routes. A refresh token is longer lived
		// and must never work as a bearer.
		payload, err := tokenMaker.VerifyToken(fields[1], token.TypeAccess)
		if err != nil {
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse(err))
			return
		}

		// The token is only as alive as its session: logout, a password
		// change elsewhere or a detected token theft block the session and
		// this token stops working at once, not when it expires.
		session, err := store.GetSession(ctx.Request.Context(), payload.SessionID)
		if err != nil || session.IsBlocked {
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				abortUnavailable(ctx)
				return
			}
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "session expired, please log in again",
				"code":  "TOKEN_REVOKED",
			})
			return
		}

		user, err := store.GetUser(ctx.Request.Context(), payload.UserUUID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				abortUnavailable(ctx)
				return
			}
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse(errors.New("unauthorized")))
			return
		}

		if user.Status != UserStatusActive {
			switch user.Status {
			case UserStatusBanned:
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error":  "sua conta foi suspensa",
					"code":   "USER_BANNED",
					"reason": user.BanReason.String,
				})
			case UserStatusDeleted:
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error": "sua conta foi excluída",
					"code":  "USER_DELETED",
				})
			default:
				ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error": "sua conta não está ativa",
					"code":  "USER_" + user.Status,
				})
			}
			return
		}

		// A password change or reset kills every token issued before it,
		// so a stolen token doesn't outlive the password the victim changed.
		if payload.IssuedAt.Add(time.Second).Before(user.PasswordChangedAt) {
			ctx.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "session expired, please log in again",
				"code":  "TOKEN_REVOKED",
			})
			return
		}

		ctx.Set(AuthorizationPayloadKey, payload)
		ctx.Set(CurrentUserKey, user)
		ctx.Next()
	}
}

// RequireAdmin exige que o usuário autenticado (já carregado pelo Auth,
// que roda antes na mesma cadeia) tenha is_admin = true.
func RequireAdmin() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		value, exists := ctx.Get(CurrentUserKey)
		if !exists {
			ctx.AbortWithStatusJSON(http.StatusForbidden, errorResponse(errors.New("forbidden")))
			return
		}

		user, ok := value.(db.User)
		if !ok || !user.IsAdmin {
			ctx.AbortWithStatusJSON(http.StatusForbidden, errorResponse(errors.New("admin access required")))
			return
		}

		ctx.Next()
	}
}

// abortUnavailable answers a failed lookup without echoing the database
// error, which can carry host names and driver details.
func abortUnavailable(ctx *gin.Context) {
	ctx.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "service temporarily unavailable"})
}

func errorResponse(err error) gin.H {
	return gin.H{"error": err.Error()}
}
