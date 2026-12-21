package handler

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (server *Server) CreateControllerDevice(ctx *gin.Context) {
	var req dto.CreateControllerDeviceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	controllerDevice, err := server.ControllerDeviceService.CreateControllerDevice(ctx, req, authPayload.UserID)
	if err != nil {
		if errors.Is(err, service.ErrAlreadyExists) {
			ctx.JSON(http.StatusConflict, errorResponse(err))
			return
		}
		serverError(ctx, err)
		return
	}
	ctx.JSON(http.StatusCreated, dto.NewControllerDeviceResponse(*controllerDevice))
}

// RegisterControllerDevice registers hardware metadata during provisioning.
// @Summary Registrar controladora via hardware
// @Tags controller-devices
// @Accept json
// @Produce json
// @Param request body dto.RegisterControllerDeviceRequest true "Dados da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Router /controller-devices/register [post]
func (server *Server) RegisterControllerDevice(ctx *gin.Context) {
	var req dto.RegisterControllerDeviceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	controllerDevice, err := server.ControllerDeviceService.RegisterControllerDevice(ctx, req)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, dto.NewControllerDeviceResponse(*controllerDevice))
}

// GetControllerDevice returns one controller owned by the authenticated user.
// @Summary Obter controladora
// @Tags controller-devices
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Router /controller-devices/{uuid} [get]
func (server *Server) GetControllerDevice(ctx *gin.Context) {
	deviceUUID, err := uuid.Parse(ctx.Param("uuid"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	controllerDevice, err := server.ControllerDeviceService.GetControllerDevice(ctx, deviceUUID, authPayload.UserID)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	rsp := dto.NewControllerDeviceResponse(*controllerDevice)
	role, err := server.MemberService.ControllerRole(ctx, authPayload.UserID, *controllerDevice)
	if err != nil {
		serverError(ctx, err)
		return
	}
	rsp.Role = role
	ctx.JSON(http.StatusOK, rsp)
}

// GetControllerDeviceByUID returns a controller by its hardware UID.
// @Summary Obter controladora por UID
// @Tags controller-devices
// @Security BearerAuth
// @Param uid path string true "UID da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Router /controller-devices/uid/{uid} [get]
func (server *Server) GetControllerDeviceByUID(ctx *gin.Context) {
	controllerDevice, err := server.ControllerDeviceService.GetControllerDeviceByUID(ctx, ctx.Param("uid"))
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}

	// Another user's controller looks like it doesn't exist. An unowned one
	// stays visible (the app checks it before claiming) minus network data.
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	owned := controllerDevice.UserID.Valid && controllerDevice.UserID.Int64 == authPayload.UserID
	if controllerDevice.UserID.Valid && !owned {
		controllerDeviceError(ctx, sql.ErrNoRows)
		return
	}
	rsp := dto.NewControllerDeviceResponse(*controllerDevice)
	if !owned {
		rsp.IpAddress = nil
		rsp.WifiSsid = nil
	}
	ctx.JSON(http.StatusOK, rsp)
}

// ClaimControllerDeviceByUID associates an unowned provisioned controller with the user.
// @Summary Reivindicar controladora
// @Tags controller-devices
// @Security BearerAuth
// @Param uid path string true "UID da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 401 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Router /controller-devices/claim/{uid} [put]
func (server *Server) ClaimControllerDeviceByUID(ctx *gin.Context) {
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	var req dto.ClaimControllerDeviceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	controllerDevice, configuration, err := server.ControllerDeviceService.ClaimControllerDeviceByUID(ctx, ctx.Param("uid"), authPayload.UserID, req)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	response := dto.NewControllerDeviceResponse(*controllerDevice)
	response.Configuration = configuration
	ctx.JSON(http.StatusOK, response)
}

// TriggerControllerDevicePairing re-enables BLE pairing on an already provisioned controller.
// @Summary Reiniciar pareamento Bluetooth
// @Tags controller-devices
// @Security BearerAuth
// @Param uid path string true "UID da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Router /controller-devices/pairing/{uid} [put]
func (server *Server) TriggerControllerDevicePairing(ctx *gin.Context) {
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	controllerDevice, err := server.ControllerDeviceService.TriggerControllerDevicePairing(ctx, ctx.Param("uid"), authPayload.UserID)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, dto.NewControllerDeviceResponse(*controllerDevice))
}

// ListControllerDevices lists every controller owned by the authenticated user.
// @Summary Listar controladoras
// @Tags controller-devices
// @Security BearerAuth
// @Param page_id query int true "Página"
// @Param page_size query int true "Itens por página"
// @Success 200 {array} dto.ControllerDeviceResponse
// @Router /controller-devices [get]
func (server *Server) ListControllerDevices(ctx *gin.Context) {
	var req dto.ListControllerDeviceRequest
	if err := ctx.ShouldBindQuery(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	devices, err := server.ControllerDeviceService.ListControllerDevices(ctx, authPayload.UserID, req.PageSize, (req.PageID-1)*req.PageSize)
	if err != nil {
		serverError(ctx, err)
		return
	}
	// The list includes controllers shared with the user: look their role
	// up only when there is one.
	var memberRoles map[int64]string
	for _, device := range devices {
		if !device.UserID.Valid || device.UserID.Int64 != authPayload.UserID {
			memberRoles, err = server.MemberService.Roles(ctx, authPayload.UserID)
			if err != nil {
				serverError(ctx, err)
				return
			}
			break
		}
	}
	response := make([]dto.ControllerDeviceResponse, 0, len(devices))
	for _, device := range devices {
		rsp := dto.NewControllerDeviceResponse(device)
		if device.UserID.Valid && device.UserID.Int64 == authPayload.UserID {
			rsp.Role = service.RoleOwner
		} else {
			rsp.Role = memberRoles[device.ID]
		}
		response = append(response, rsp)
	}
	ctx.JSON(http.StatusOK, response)
}

// UnlinkControllerDeviceFromUser removes ownership from a controller.
// @Summary Desvincular controladora
// @Tags controller-devices
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Router /controller-devices/unlink/{uuid} [put]
func (server *Server) UnlinkControllerDeviceFromUser(ctx *gin.Context) {
	deviceUUID, err := uuid.Parse(ctx.Param("uuid"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	controllerDevice, err := server.ControllerDeviceService.UnlinkControllerDeviceFromUser(ctx, deviceUUID, authPayload.UserID)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, dto.NewControllerDeviceResponse(*controllerDevice))
}

// UpdateNameControllerDevice renames an owned controller.
// @Summary Renomear controladora
// @Tags controller-devices
// @Security BearerAuth
// @Param uuid path string true "UUID da controladora"
// @Param request body dto.UpdateNameControllerDeviceRequest true "Novo nome"
// @Success 200 {object} dto.ControllerDeviceResponse
// @Router /controller-devices/name/{uuid} [put]
func (server *Server) UpdateNameControllerDevice(ctx *gin.Context) {
	var req dto.UpdateNameControllerDeviceRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	deviceUUID, err := uuid.Parse(ctx.Param("uuid"))
	if err != nil {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	authPayload := ctx.MustGet(middleware.AuthorizationPayloadKey).(*token.Payload)
	controllerDevice, err := server.ControllerDeviceService.UpdateNameControllerDevice(ctx, deviceUUID, req.Name, authPayload.UserID)
	if err != nil {
		controllerDeviceError(ctx, err)
		return
	}
	ctx.JSON(http.StatusOK, dto.NewControllerDeviceResponse(*controllerDevice))
}

func controllerDeviceError(ctx *gin.Context, err error) {
	if errors.Is(err, service.ErrInvalidControllerDeviceUID) {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	if errors.Is(err, service.ErrControllerDeviceConflict) {
		ctx.JSON(http.StatusConflict, errorResponse(err))
		return
	}
	if errors.Is(err, service.ErrInvalidMqttPassword) ||
		errors.Is(err, service.ErrInvalidClaimToken) ||
		errors.Is(err, service.ErrInvalidClaimHash) {
		ctx.JSON(http.StatusBadRequest, errorResponse(err))
		return
	}
	// Codes the app acts on: retry while the controller is still joining
	// Wi-Fi, or tell the user to pair again.
	if errors.Is(err, service.ErrStopIrrigationFirst) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "irrigation_active"})
		return
	}
	if errors.Is(err, service.ErrControllerClaimNotReady) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "claim_not_ready"})
		return
	}
	if errors.Is(err, service.ErrControllerClaimRejected) {
		ctx.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "claim_token_invalid"})
		return
	}
	if errors.Is(err, service.ErrControllerClaimHashConflict) {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "code": "claim_hash_conflict"})
		return
	}
	if errors.Is(err, service.ErrDeviceUIDConflict) {
		ctx.JSON(http.StatusConflict, errorResponse(err))
		return
	}
	if errors.Is(err, service.ErrMqttUnavailable) {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"error": "broker MQTT indisponível, tente novamente"})
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		ctx.JSON(http.StatusNotFound, errorResponse(err))
		return
	}
	if errors.Is(err, service.ErrDeviceNotOwned) {
		ctx.JSON(http.StatusForbidden, errorResponse(err))
		return
	}
	serverError(ctx, err)
}
