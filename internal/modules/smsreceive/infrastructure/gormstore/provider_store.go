package gormstore

import (
	"errors"
	"strings"
	"time"

	smsreceivecontract "github.com/dujiao-next/internal/modules/smsreceive/contract"
	smsreceivedomain "github.com/dujiao-next/internal/modules/smsreceive/domain"

	"gorm.io/gorm"
)

type ProviderStore struct {
	db *gorm.DB
}

var _ smsreceivecontract.ProviderStore = (*ProviderStore)(nil)

func NewProviderStore(db *gorm.DB) *ProviderStore {
	return &ProviderStore{db: db}
}

func (s *ProviderStore) Create(provider *smsreceivedomain.Provider) error {
	return s.db.Create(provider).Error
}

func (s *ProviderStore) Update(provider *smsreceivedomain.Provider) error {
	return s.db.Save(provider).Error
}

func (s *ProviderStore) Delete(id uint) error {
	now := time.Now()
	return s.db.Model(&smsreceivedomain.Provider{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Updates(map[string]interface{}{
			"deleted_at": now,
			"updated_at": now,
		}).Error
}

func (s *ProviderStore) GetByID(id uint) (*smsreceivedomain.Provider, error) {
	var provider smsreceivedomain.Provider
	err := s.db.Where("id = ? AND deleted_at IS NULL", id).First(&provider).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &provider, nil
}

func (s *ProviderStore) List(filter smsreceivecontract.ProviderListFilter) ([]smsreceivedomain.Provider, int64, error) {
	query := s.db.Model(&smsreceivedomain.Provider{}).Where("deleted_at IS NULL")
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if protocol := strings.TrimSpace(filter.Protocol); protocol != "" {
		query = query.Where("protocol = ?", protocol)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if filter.Page > 0 && filter.PageSize > 0 {
		query = query.Offset((filter.Page - 1) * filter.PageSize).Limit(filter.PageSize)
	}
	var list []smsreceivedomain.Provider
	if err := query.Order("id DESC").Find(&list).Error; err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func (s *ProviderStore) UpdateCheckResult(id uint, balance string, ok bool, checkedAt time.Time) error {
	return s.db.Model(&smsreceivedomain.Provider{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Updates(map[string]interface{}{
			"last_balance":    balance,
			"last_check_ok":   ok,
			"last_checked_at": checkedAt,
			"updated_at":      checkedAt,
		}).Error
}
