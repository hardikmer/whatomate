package handlers

import (
	"os"
	"time"

	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// termsText returns the configured terms text, or "" when the feature is off
// or the file can't be read.
func (a *App) termsText() string {
	if a.Config.Terms.Version == "" || a.Config.Terms.File == "" {
		return ""
	}
	b, err := os.ReadFile(a.Config.Terms.File)
	if err != nil {
		a.Log.Error("Failed to read terms file", "file", a.Config.Terms.File, "error", err)
		return ""
	}
	return string(b)
}

// GetTerms tells the frontend whether the current user still has to accept
// the terms of use for this organization. Super admins never do.
func (a *App) GetTerms(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	text := a.termsText()
	if text == "" || a.IsSuperAdmin(userID) {
		return r.SendEnvelope(map[string]any{"required": false})
	}
	var acc models.TermsAcceptance
	err = a.DB.Where("user_id = ? AND organization_id = ? AND version = ?", userID, orgID, a.Config.Terms.Version).
		First(&acc).Error
	resp := map[string]any{"required": err != nil, "version": a.Config.Terms.Version}
	if err != nil {
		resp["text"] = text
	} else {
		resp["accepted_at"] = acc.AcceptedAt
	}
	return r.SendEnvelope(resp)
}

// AcceptTerms records the current user's acceptance of the current terms.
func (a *App) AcceptTerms(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	var req struct {
		Version string `json:"version"`
	}
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if a.termsText() == "" || req.Version != a.Config.Terms.Version {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "These terms are out of date, please reload", nil, "")
	}
	var user models.User
	if err := a.DB.Select("id", "email").First(&user, "id = ?", userID).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	acc := models.TermsAcceptance{
		UserID:         userID,
		OrganizationID: orgID,
		Version:        req.Version,
		AcceptedAt:     time.Now(),
		IP:             middleware.ClientIP(r, a.Config.RateLimit.TrustProxy),
		UserAgent:      truncateString(string(r.RequestCtx.UserAgent()), 512),
		Email:          user.Email,
	}
	if err := a.DB.Where("user_id = ? AND organization_id = ? AND version = ?", userID, orgID, req.Version).
		FirstOrCreate(&acc).Error; err != nil {
		a.Log.Error("Failed to record terms acceptance", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Could not save, please try again", nil, "")
	}
	a.Log.Info("Terms accepted", "user", user.Email, "org_id", orgID, "version", req.Version, "ip", acc.IP)
	return r.SendEnvelope(map[string]any{"accepted_at": acc.AcceptedAt, "version": acc.Version})
}
