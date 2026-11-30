package models

import (
	"time"

	"github.com/google/uuid"
)

// TermsAcceptance records that a user accepted a version of the terms of use
// for an organization: who, which version, when, and from where.
type TermsAcceptance struct {
	BaseModel
	UserID         uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_terms_user_org_version" json:"user_id"`
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_terms_user_org_version" json:"organization_id"`
	Version        string    `gorm:"size:50;not null;uniqueIndex:idx_terms_user_org_version" json:"version"`
	AcceptedAt     time.Time `gorm:"not null" json:"accepted_at"`
	IP             string    `gorm:"size:64" json:"ip"`
	UserAgent      string    `gorm:"size:512" json:"user_agent"`
	Email          string    `gorm:"size:255" json:"email"`
}

func (TermsAcceptance) TableName() string { return "terms_acceptances" }
