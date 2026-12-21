package handler

import (
	"errors"
	"net/http"

	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/gin-gonic/gin"
)

func whatsappResponse(s service.WhatsappStatus) dto.WhatsappStatusResponse {
	return dto.WhatsappStatusResponse{
		Available:   s.Available,
		Phone:       s.Phone,
		Verified:    s.Verified,
		Enabled:     s.Enabled,
		CodePending: s.CodePending,
	}
}

func whatsappError(ctx *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrWhatsappUnavailable):
		ctx.JSON(http.StatusServiceUnavailable, errorResponse(err))
	case errors.Is(err, service.ErrInvalidPhone), errors.Is(err, service.ErrInvalidWhatsappCode):
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
	case errors.Is(err, service.ErrWhatsappNotVerified):
		ctx.JSON(http.StatusConflict, errorResponse(err))
	default:
		serverError(ctx, err)
	}
}

// GetWhatsappChannel tells whether WhatsApp alerts are available and the
// state of the user's number.
// @Summary Estado dos alertas por WhatsApp
// @Tags notifications
// @Security BearerAuth
// @Success 200 {object} dto.WhatsappStatusResponse
// @Router /notification-channels/whatsapp [get]
func (server *Server) GetWhatsappChannel(ctx *gin.Context) {
	status, err := server.WhatsappService.Status(ctx, authUserID(ctx))
	if err != nil {
		whatsappError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, whatsappResponse(status))
}

// StartWhatsappVerification saves the number and sends it a 6-digit code.
// @Summary Cadastrar número de WhatsApp
// @Tags notifications
// @Security BearerAuth
// @Param body body dto.StartWhatsappVerificationRequest true "Número"
// @Success 202 {object} dto.WhatsappStatusResponse
// @Router /notification-channels/whatsapp [put]
func (server *Server) StartWhatsappVerification(ctx *gin.Context) {
	var req dto.StartWhatsappVerificationRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	status, err := server.WhatsappService.StartVerification(ctx, authUserID(ctx), req.Phone)
	if err != nil {
		whatsappError(ctx, err)
		return
	}
	ctx.JSON(http.StatusAccepted, whatsappResponse(status))
}

// ConfirmWhatsapp checks the code sent to the number and turns alerts on.
// @Summary Confirmar número de WhatsApp
// @Tags notifications
// @Security BearerAuth
// @Param body body dto.ConfirmWhatsappRequest true "Código"
// @Success 200 {object} dto.WhatsappStatusResponse
// @Router /notification-channels/whatsapp/verify [post]
func (server *Server) ConfirmWhatsapp(ctx *gin.Context) {
	var req dto.ConfirmWhatsappRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	status, err := server.WhatsappService.Confirm(ctx, authUserID(ctx), req.Code)
	if err != nil {
		whatsappError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, whatsappResponse(status))
}

// SetWhatsappEnabled pauses or resumes alerts to the confirmed number.
// @Summary Ligar/desligar alertas por WhatsApp
// @Tags notifications
// @Security BearerAuth
// @Param body body dto.SetWhatsappEnabledRequest true "Ligado"
// @Success 200 {object} dto.WhatsappStatusResponse
// @Router /notification-channels/whatsapp [patch]
func (server *Server) SetWhatsappEnabled(ctx *gin.Context) {
	var req dto.SetWhatsappEnabledRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	status, err := server.WhatsappService.SetEnabled(ctx, authUserID(ctx), *req.Enabled)
	if err != nil {
		whatsappError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, whatsappResponse(status))
}

// RemoveWhatsapp forgets the number.
// @Summary Remover número de WhatsApp
// @Tags notifications
// @Security BearerAuth
// @Success 204
// @Router /notification-channels/whatsapp [delete]
func (server *Server) RemoveWhatsapp(ctx *gin.Context) {
	if err := server.WhatsappService.Remove(ctx, authUserID(ctx)); err != nil {
		whatsappError(ctx, err)
		return
	}
	ctx.Status(http.StatusNoContent)
}
