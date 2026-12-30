package domain

import "time"

// Channel 半自动直充渠道配置表（如 xxchun-manual）。
type Channel struct {
	ID                  uint       `gorm:"primarykey" json:"id"`
	ChannelType         string     `gorm:"type:varchar(40);not null;uniqueIndex" json:"channel_type"`
	Name                string     `gorm:"type:varchar(100);not null" json:"name"`
	BaseURL             string     `gorm:"type:varchar(255);not null" json:"base_url"`
	CookieEncrypted     string     `gorm:"type:text" json:"-"`
	UserAgent           string     `gorm:"type:varchar(255)" json:"user_agent"`
	Status              string     `gorm:"type:varchar(20);not null;default:'active';index" json:"status"`
	AutoDeliverOnVerify bool       `gorm:"not null;default:true" json:"auto_deliver_on_verify"`
	LastCheckedAt       *time.Time `json:"last_checked_at,omitempty"`
	LastCheckOK         bool       `gorm:"not null;default:false" json:"last_check_ok"`
	LastAccount         string     `gorm:"type:varchar(160)" json:"last_account,omitempty"`
	LastError           string     `gorm:"type:text" json:"last_error,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`

	HasCookie      bool   `gorm:"-" json:"has_cookie"`
	CredentialKind string `gorm:"-" json:"credential_kind,omitempty"`
}

func (Channel) TableName() string {
	return "semiauto_channels"
}
