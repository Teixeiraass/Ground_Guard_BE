package dto

type WhatsappStatusResponse struct {
	// Available is false while the server has no WhatsApp provider: the app
	// hides the channel.
	Available   bool   `json:"available"`
	Phone       string `json:"phone,omitempty"`
	Verified    bool   `json:"verified"`
	Enabled     bool   `json:"enabled"`
	CodePending bool   `json:"code_pending"`
}

type StartWhatsappVerificationRequest struct {
	Phone string `json:"phone" binding:"required,min=8,max=25"`
}

type ConfirmWhatsappRequest struct {
	Code string `json:"code" binding:"required,len=6,numeric"`
}

type SetWhatsappEnabledRequest struct {
	Enabled *bool `json:"enabled" binding:"required"`
}
