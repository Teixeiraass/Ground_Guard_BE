package routes

import "github.com/gin-gonic/gin"

type NotificationHandler interface {
	ListNotifications(c *gin.Context)
	MarkNotificationRead(c *gin.Context)
	MarkAllNotificationsRead(c *gin.Context)
	ListNotificationPreferences(c *gin.Context)
	UpdateNotificationPreference(c *gin.Context)
	RegisterPushToken(c *gin.Context)
	DeletePushToken(c *gin.Context)
	GetWhatsappChannel(c *gin.Context)
	StartWhatsappVerification(c *gin.Context)
	ConfirmWhatsapp(c *gin.Context)
	SetWhatsappEnabled(c *gin.Context)
	RemoveWhatsapp(c *gin.Context)
}

func registerNotificationRoutes(authRoutes gin.IRoutes, h NotificationHandler) {
	authRoutes.GET("/notifications", h.ListNotifications)
	authRoutes.PATCH("/notifications/:uuid/read", h.MarkNotificationRead)
	authRoutes.PATCH("/notifications/read-all", h.MarkAllNotificationsRead)
	authRoutes.GET("/notification-preferences", h.ListNotificationPreferences)
	authRoutes.PUT("/notification-preferences/:type", h.UpdateNotificationPreference)
	authRoutes.POST("/push-tokens", h.RegisterPushToken)
	authRoutes.DELETE("/push-tokens/:token", h.DeletePushToken)

	// Critical alerts on WhatsApp, once the number is confirmed.
	authRoutes.GET("/notification-channels/whatsapp", h.GetWhatsappChannel)
	authRoutes.PUT("/notification-channels/whatsapp", rl.whatsappCode, h.StartWhatsappVerification)
	authRoutes.POST("/notification-channels/whatsapp/verify", rl.whatsappVerify, h.ConfirmWhatsapp)
	authRoutes.PATCH("/notification-channels/whatsapp", h.SetWhatsappEnabled)
	authRoutes.DELETE("/notification-channels/whatsapp", h.RemoveWhatsapp)
}
