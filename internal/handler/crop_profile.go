package handler

import (
	"net/http"

	"github.com/Teixeiraass/ground_guard_be/internal/crops"
	"github.com/gin-gonic/gin"
)

type cropProfilesResponse struct {
	Crops []crops.Crop `json:"crops"`
	Soils []crops.Soil `json:"soils"`
}

// ListCropProfiles godoc
// @Summary      Perfis de cultura
// @Description  Culturas, fases e tipos de solo para sugerir as preferências de irrigação.
// @Tags         irrigation
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} cropProfilesResponse
// @Router       /crop_profiles [get]
func (server *Server) ListCropProfiles(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, cropProfilesResponse{Crops: crops.Catalog(), Soils: crops.Soils()})
}

// SuggestCropSettings godoc
// @Summary      Sugestão de irrigação por cultura
// @Description  Valores sugeridos de umidade, espera, duração e máximo por dia para uma cultura, fase e solo.
// @Tags         irrigation
// @Produce      json
// @Security     BearerAuth
// @Param        crop  query string true "Cultura"
// @Param        phase query string true "Fase"
// @Param        soil  query string true "Tipo de solo"
// @Success      200 {object} crops.Suggestion
// @Failure      400 {object} map[string]interface{} "Combinação desconhecida"
// @Router       /crop_profiles/suggestion [get]
func (server *Server) SuggestCropSettings(ctx *gin.Context) {
	suggestion, ok := crops.Suggest(ctx.Query("crop"), ctx.Query("phase"), ctx.Query("soil"))
	if !ok {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "cultura, fase ou solo desconhecido"})
		return
	}
	ctx.JSON(http.StatusOK, suggestion)
}
