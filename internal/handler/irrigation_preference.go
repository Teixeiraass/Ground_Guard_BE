package handler

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// CreateIrrigationPreference godoc
// @Summary      Create an irrigation preference
// @Description  Creates a new irrigation preference configuration for a specific device based on its UUID.
// @Tags         Irrigation Preferences
// @Accept       json
// @Produce      json
// @Param        request body dto.CreateIrrigationPreferenceRequest true "Irrigation Preference Request Body"
// @Success      201  {object}  dto.IrrigationPreferenceResponse
// @Failure      400  {object}  object  "Bad Request - Invalid input or UUID"
// @Failure      404  {object}  object  "Not Found - Device not found"
// @Failure      500  {object}  object  "Internal Server Error - Database or server issues"
// @Router       /irrigation-preferences [post]
func (server *Server) CreateIrrigationPreference(ctx *gin.Context) {
	var req dto.CreateIrrigationPreferenceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	irrigationPreference, err := server.IrrigationService.CreateIrrigationPreference(ctx, req, ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload).UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			ctx.JSON(http.StatusNotFound, errorResponse(err))
			return
		}
		if errors.Is(err, service.ErrAlreadyExists) {
			ctx.JSON(http.StatusConflict, errorResponse(err))
			return
		}
		if errors.Is(err, service.ErrInvalidCropProfile) {
			ctx.JSON(http.StatusBadRequest, errorResponse(err))
			return
		}
		if errors.Is(err, service.ErrDeviceNotOwned) {
			ctx.JSON(http.StatusForbidden, errorResponse(err))
			return
		}
		log.Printf("erro ao criar irrigation preference: %v", err)
		serverError(ctx, err)
		return
	}

	ctx.JSON(http.StatusCreated, dto.NewIrrigationPreferenceResponse(*irrigationPreference))
}

// GetIrrigationPreference godoc
// @Summary      Get an irrigation preference by ID
// @Description  Retrieves the details of a specific irrigation preference using its ID.
// @Tags         Irrigation Preferences
// @Accept       json
// @Produce      json
// @Param        id   path      string  true  "Irrigation Preference ID" format(uuid)
// @Success      200  {object}  dto.IrrigationPreferenceResponse
// @Failure      400  {object}  object  "Bad Request - Invalid ID format"
// @Failure      404  {object}  object  "Not Found - Irrigation preference not found"
// @Failure      500  {object}  object  "Internal Server Error - Database or server issues"
// @Router       /irrigation-preferences/{id} [get]
func (server *Server) GetIrrigationPreference(ctx *gin.Context) {
	var req dto.GetIrrigationPreferenceRequest
	if err := ctx.ShouldBindUri(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	irrigationPreferenceUUID, err := uuid.Parse(req.UUID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	irrigationPreference, err := server.IrrigationService.GetIrrigationPreference(ctx, irrigationPreferenceUUID, ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload).UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			ctx.JSON(http.StatusNotFound, errorResponse(err))
			return
		}

		serverError(ctx, err)
		return
	}

	ctx.JSON(http.StatusOK, dto.NewIrrigationPreferenceResponse(*irrigationPreference))
}

// ListDeviceIrrigationPreferences godoc
// @Summary      Get irrigation preferences by Device UUID
// @Description  Retrieves all irrigation preferences associated with a specific device using the device's UUID.
// @Tags         Irrigation Preferences
// @Accept       json
// @Produce      json
// @Param        device_id  path      string  true  "Device UUID" format(uuid)
// @Success      200        {array}   dto.IrrigationPreferenceResponse
// @Failure      400        {object}  object  "Bad Request - Invalid Device UUID format"
// @Failure      404        {object}  object  "Not Found - Device or preferences not found"
// @Failure      500        {object}  object  "Internal Server Error - Database or server issues"
// @Router       /devices/{device_id}/irrigation-preferences [get]
func (server *Server) GetIrrigationPreferenceByDevice(ctx *gin.Context) {
	var req dto.GetIrrigationPreferenceRequest
	if err := ctx.ShouldBindUri(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	deviceUUID, err := uuid.Parse(req.UUID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	irrigationPreference, err := server.IrrigationService.GetIrrigationPreferenceByDevice(ctx, deviceUUID, ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload).UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			ctx.JSON(http.StatusNotFound, errorResponse(err))
			return
		}

		serverError(ctx, err)
		return
	}

	ctx.JSON(http.StatusOK, dto.NewIrrigationPreferenceResponse(*irrigationPreference))
}

// UpdateIrrigationPreference godoc
// @Summary      Atualizar preferência de irrigação
// @Description  Altera só os campos enviados da preferência de irrigação de um sensor do usuário.
// @Tags         Irrigation Preferences
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        uuid     path  string                                 true  "UUID da preferência"
// @Param        request  body  dto.UpdateIrrigationPreferenceRequest  true  "Campos a alterar"
// @Success      200  {object}  dto.IrrigationPreferenceResponse
// @Failure      400  {object}  map[string]interface{} "Bad Request"
// @Failure      404  {object}  map[string]interface{} "Not Found"
// @Router       /irrigation_preference/{uuid} [put]
func (server *Server) UpdateIrrigationPreference(ctx *gin.Context) {
	preferenceUUID, err := uuid.Parse(ctx.Param("uuid"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	var req dto.UpdateIrrigationPreferenceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}

	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	preference, err := server.IrrigationService.UpdateIrrigationPreference(ctx, preferenceUUID, req, authPayload.UserID)
	if err != nil {
		// Another user's preference is reported as not found.
		if errors.Is(err, sql.ErrNoRows) {
			ctx.JSON(http.StatusNotFound, errorResponse(err))
			return
		}
		if errors.Is(err, service.ErrInvalidStartTime) || errors.Is(err, service.ErrInvalidCropProfile) {
			ctx.JSON(http.StatusBadRequest, errorResponse(err))
			return
		}
		// A viewer of a shared property can't change its settings.
		if errors.Is(err, service.ErrDeviceNotOwned) {
			ctx.JSON(http.StatusForbidden, errorResponse(err))
			return
		}
		serverError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, dto.NewIrrigationPreferenceResponse(*preference))
}
