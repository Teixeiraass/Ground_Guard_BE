package routes

import "github.com/gin-gonic/gin"

type IrrigationHandler interface {
	CreateIrrigationPreference(c *gin.Context)
	GetIrrigationPreference(c *gin.Context)
	GetIrrigationPreferenceByDevice(c *gin.Context)
	UpdateIrrigationPreference(c *gin.Context)
	ListCropProfiles(c *gin.Context)
	SuggestCropSettings(c *gin.Context)
}

func registerIrrigationPreferencesRoutes(authRoutes gin.IRoutes, h IrrigationHandler) {
	authRoutes.POST("/irrigation_preference", h.CreateIrrigationPreference)
	authRoutes.GET("/irrigation_preference/:uuid", h.GetIrrigationPreference)
	authRoutes.PUT("/irrigation_preference/:uuid", h.UpdateIrrigationPreference)
	authRoutes.GET("/irrigation_preference/device/:uuid", h.GetIrrigationPreferenceByDevice)
	authRoutes.GET("/crop_profiles", h.ListCropProfiles)
	authRoutes.GET("/crop_profiles/suggestion", h.SuggestCropSettings)
}
