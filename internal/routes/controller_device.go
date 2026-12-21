package routes

import "github.com/gin-gonic/gin"

type ControllerDeviceHandler interface {
	CreateControllerDevice(c *gin.Context)
	RegisterControllerDevice(c *gin.Context)
	GetControllerDevice(c *gin.Context)
	GetControllerDeviceByUID(c *gin.Context)
	ClaimControllerDeviceByUID(c *gin.Context)
	TriggerControllerDevicePairing(c *gin.Context)
	ListControllerDevices(c *gin.Context)
	UnlinkControllerDeviceFromUser(c *gin.Context)
	UpdateNameControllerDevice(c *gin.Context)
	CreateControllerInvite(c *gin.Context)
	ListControllerInvites(c *gin.Context)
	RevokeControllerInvite(c *gin.Context)
	AcceptControllerInvite(c *gin.Context)
	ListControllerMembers(c *gin.Context)
	UpdateControllerMember(c *gin.Context)
	RemoveControllerMember(c *gin.Context)
	LeaveController(c *gin.Context)
}

func registerControllerDeviceRoutes(router gin.IRoutes, h ControllerDeviceHandler) {
	router.POST("/controller-devices/register", rl.deviceRegister, h.RegisterControllerDevice)
}

func registerAuthControllerDeviceRoutes(authRoutes gin.IRoutes, h ControllerDeviceHandler) {
	authRoutes.GET("/controller-devices", h.ListControllerDevices)
	authRoutes.GET("/controller-devices/:uuid", h.GetControllerDevice)
	authRoutes.GET("/controller-devices/uid/:uid", h.GetControllerDeviceByUID)
	authRoutes.PUT("/controller-devices/claim/:uid", h.ClaimControllerDeviceByUID)
	authRoutes.PUT("/controller-devices/pairing/:uid", h.TriggerControllerDevicePairing)
	authRoutes.PUT("/controller-devices/unlink/:uuid", h.UnlinkControllerDeviceFromUser)
	authRoutes.PUT("/controller-devices/name/:uuid", h.UpdateNameControllerDevice)

	// Sharing a property with other people.
	authRoutes.POST("/controller-devices/:uuid/invites", h.CreateControllerInvite)
	authRoutes.GET("/controller-devices/:uuid/invites", h.ListControllerInvites)
	authRoutes.DELETE("/controller-devices/:uuid/invites/:invite_uuid", h.RevokeControllerInvite)
	authRoutes.POST("/controller-invites/accept", rl.inviteAccept, h.AcceptControllerInvite)
	authRoutes.GET("/controller-devices/:uuid/members", h.ListControllerMembers)
	authRoutes.PUT("/controller-devices/:uuid/members/:user_uuid", h.UpdateControllerMember)
	authRoutes.DELETE("/controller-devices/:uuid/members/:user_uuid", h.RemoveControllerMember)
	authRoutes.DELETE("/controller-devices/:uuid/membership", h.LeaveController)
}

// Creating a controller with an arbitrary UID pre-assigns ownership, which
// would let anyone hijack a device; normal users go through register+claim.
func registerAdminControllerDeviceRoutes(adminRoutes gin.IRoutes, h ControllerDeviceHandler) {
	adminRoutes.POST("/controller-devices", h.CreateControllerDevice)
}
