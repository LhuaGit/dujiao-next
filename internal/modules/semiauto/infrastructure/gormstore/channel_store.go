package gormstore

import (
	"errors"
	"strings"
	"time"

	semiautocontract "github.com/dujiao-next/internal/modules/semiauto/contract"
	semiautodomain "github.com/dujiao-next/internal/modules/semiauto/domain"
	"github.com/dujiao-next/internal/semiautoapi"

	"gorm.io/gorm"
)

// ChannelStore 半自动直充渠道配置 GORM 仓储。
type ChannelStore struct {
	db *gorm.DB
}

var _ semiautocontract.ChannelStore = (*ChannelStore)(nil)

func NewChannelStore(db *gorm.DB) *ChannelStore {
	return &ChannelStore{db: db}
}

func (s *ChannelStore) GetByType(channelType string) (*semiautodomain.Channel, error) {
	normalized := semiautoapi.NormalizeChannelType(channelType)
	if normalized == "" {
		normalized = strings.ToLower(strings.TrimSpace(channelType))
	}
	var ch semiautodomain.Channel
	if err := s.db.Where("channel_type = ?", normalized).First(&ch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	decorateChannel(&ch)
	return &ch, nil
}

func (s *ChannelStore) List() ([]semiautodomain.Channel, error) {
	var rows []semiautodomain.Channel
	if err := s.db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		decorateChannel(&rows[i])
	}
	return rows, nil
}

func (s *ChannelStore) Upsert(channel *semiautodomain.Channel) error {
	if channel == nil {
		return semiautocontract.ErrChannelInvalid
	}
	now := time.Now().UTC()
	var existing semiautodomain.Channel
	err := s.db.Where("channel_type = ?", channel.ChannelType).First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if channel.CreatedAt.IsZero() {
			channel.CreatedAt = now
		}
		channel.UpdatedAt = now
		if createErr := s.db.Create(channel).Error; createErr != nil {
			return createErr
		}
		decorateChannel(channel)
		return nil
	}
	channel.ID = existing.ID
	channel.CreatedAt = existing.CreatedAt
	channel.UpdatedAt = now
	if saveErr := s.db.Model(&semiautodomain.Channel{}).Where("id = ?", existing.ID).Updates(map[string]interface{}{
		"name":                   channel.Name,
		"base_url":               channel.BaseURL,
		"cookie_encrypted":       channel.CookieEncrypted,
		"user_agent":             channel.UserAgent,
		"status":                 channel.Status,
		"auto_deliver_on_verify": channel.AutoDeliverOnVerify,
		"last_checked_at":        channel.LastCheckedAt,
		"last_check_ok":          channel.LastCheckOK,
		"last_account":           channel.LastAccount,
		"last_error":             channel.LastError,
		"updated_at":             channel.UpdatedAt,
	}).Error; saveErr != nil {
		return saveErr
	}
	decorateChannel(channel)
	return nil
}

func (s *ChannelStore) UpdateFields(id uint, updates map[string]interface{}) error {
	if id == 0 || len(updates) == 0 {
		return nil
	}
	return s.db.Model(&semiautodomain.Channel{}).Where("id = ?", id).Updates(updates).Error
}

func decorateChannel(ch *semiautodomain.Channel) {
	if ch == nil {
		return
	}
	ch.HasCookie = strings.TrimSpace(ch.CookieEncrypted) != ""
	if spec, ok := semiautoapi.ChannelByType(ch.ChannelType); ok {
		ch.CredentialKind = spec.CredentialKind
	}
}
