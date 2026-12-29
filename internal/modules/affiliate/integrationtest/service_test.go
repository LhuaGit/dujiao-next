package integrationtest

import (
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"testing"
	"time"

	affiliateapp "github.com/dujiao-next/internal/modules/affiliate/application"
	affiliatecontract "github.com/dujiao-next/internal/modules/affiliate/contract"
	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	affiliategormstore "github.com/dujiao-next/internal/modules/affiliate/infrastructure/gormstore"

	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	"github.com/dujiao-next/internal/testkit/memorysettings"

	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsintegration "github.com/dujiao-next/internal/modules/settings/schema/integration"

	"github.com/dujiao-next/internal/constants"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestResolveOrderAffiliateSnapshotPreferLatestVisitorClick(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)

	promoterA := createAffiliateTestUser(t, db, "affiliate-a@example.com")
	promoterB := createAffiliateTestUser(t, db, "affiliate-b@example.com")
	profileA := createAffiliateTestProfile(t, db, promoterA.ID, "AFFA0001", constants.AffiliateProfileStatusActive)
	profileB := createAffiliateTestProfile(t, db, promoterB.ID, "AFFB0002", constants.AffiliateProfileStatusActive)

	visitorKey := "visitor-key-priority"
	now := time.Now()
	createAffiliateTestClick(t, db, profileA.ID, visitorKey, now.Add(-2*time.Hour))
	createAffiliateTestClick(t, db, profileB.ID, visitorKey, now.Add(-1*time.Hour))

	profileID, code, err := svc.ResolveOrderAffiliateSnapshot(0, profileA.AffiliateCode, visitorKey)
	if err != nil {
		t.Fatalf("resolve snapshot failed: %v", err)
	}
	if profileID == nil || *profileID != profileB.ID {
		t.Fatalf("expected latest clicked profile %d, got %+v", profileB.ID, profileID)
	}
	if code != profileB.AffiliateCode {
		t.Fatalf("expected latest clicked code %s, got %s", profileB.AffiliateCode, code)
	}
}

func TestResolveOrderAffiliateSnapshotFallbackToCodeWhenNoVisitorClick(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)

	promoter := createAffiliateTestUser(t, db, "affiliate-fallback@example.com")
	profile := createAffiliateTestProfile(t, db, promoter.ID, "AFFF0003", constants.AffiliateProfileStatusActive)

	profileID, code, err := svc.ResolveOrderAffiliateSnapshot(0, profile.AffiliateCode, "visitor-key-not-found")
	if err != nil {
		t.Fatalf("resolve snapshot failed: %v", err)
	}
	if profileID == nil || *profileID != profile.ID {
		t.Fatalf("expected fallback profile %d, got %+v", profile.ID, profileID)
	}
	if code != profile.AffiliateCode {
		t.Fatalf("expected fallback code %s, got %s", profile.AffiliateCode, code)
	}
}

func TestResolveOrderAffiliateSnapshotRejectSelfByVisitorClick(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)

	promoter := createAffiliateTestUser(t, db, "affiliate-self@example.com")
	profile := createAffiliateTestProfile(t, db, promoter.ID, "AFFS0004", constants.AffiliateProfileStatusActive)
	createAffiliateTestClick(t, db, profile.ID, "visitor-key-self", time.Now().Add(-10*time.Minute))

	profileID, code, err := svc.ResolveOrderAffiliateSnapshot(promoter.ID, "AFFF9999", "visitor-key-self")
	if err != nil {
		t.Fatalf("resolve snapshot failed: %v", err)
	}
	if profileID != nil || code != "" {
		t.Fatalf("expected self-order attribution ignored, got profile=%+v code=%q", profileID, code)
	}
}

func TestUpdateAffiliateProfileStatus(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)

	user := createAffiliateTestUser(t, db, "affiliate-status@example.com")
	profile := createAffiliateTestProfile(t, db, user.ID, "AFFST001", constants.AffiliateProfileStatusActive)

	disabled, err := svc.UpdateAffiliateProfileStatus(profile.ID, constants.AffiliateProfileStatusDisabled)
	if err != nil {
		t.Fatalf("disable profile failed: %v", err)
	}
	if disabled == nil || disabled.Status != constants.AffiliateProfileStatusDisabled {
		t.Fatalf("expected disabled status, got %+v", disabled)
	}

	enabled, err := svc.UpdateAffiliateProfileStatus(profile.ID, constants.AffiliateProfileStatusActive)
	if err != nil {
		t.Fatalf("enable profile failed: %v", err)
	}
	if enabled == nil || enabled.Status != constants.AffiliateProfileStatusActive {
		t.Fatalf("expected active status, got %+v", enabled)
	}
}

func TestBatchUpdateAffiliateProfileStatus(t *testing.T) {
	svc, db, store := setupAffiliateServiceTest(t)

	userA := createAffiliateTestUser(t, db, "affiliate-batch-a@example.com")
	userB := createAffiliateTestUser(t, db, "affiliate-batch-b@example.com")
	profileA := createAffiliateTestProfile(t, db, userA.ID, "AFFBT001", constants.AffiliateProfileStatusActive)
	profileB := createAffiliateTestProfile(t, db, userB.ID, "AFFBT002", constants.AffiliateProfileStatusActive)

	updated, err := svc.BatchUpdateAffiliateProfileStatus([]uint{profileA.ID, profileB.ID}, constants.AffiliateProfileStatusDisabled)
	if err != nil {
		t.Fatalf("batch disable failed: %v", err)
	}
	if updated != 2 {
		t.Fatalf("expected updated 2, got %d", updated)
	}

	reloadedA, err := store.GetProfileByID(profileA.ID)
	if err != nil || reloadedA == nil {
		t.Fatalf("reload profileA failed: %v", err)
	}
	reloadedB, err := store.GetProfileByID(profileB.ID)
	if err != nil || reloadedB == nil {
		t.Fatalf("reload profileB failed: %v", err)
	}
	if reloadedA.Status != constants.AffiliateProfileStatusDisabled || reloadedB.Status != constants.AffiliateProfileStatusDisabled {
		t.Fatalf("unexpected statuses after batch disable: %s, %s", reloadedA.Status, reloadedB.Status)
	}
}

// 看板必须带出推广账号状态和用户独立返佣比例，前台据此展示。
func TestGetUserDashboardExposesProfileStatus(t *testing.T) {
	svc, db, store := setupAffiliateServiceTest(t)
	if err := db.AutoMigrate(&affiliatedomain.Commission{}, &affiliatedomain.Click{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, status := range []string{constants.AffiliateProfileStatusActive, constants.AffiliateProfileStatusDisabled} {
		user := createAffiliateTestUser(t, db, status+"@example.com")
		profile := createAffiliateTestProfile(t, db, user.ID, "ST"+status[:3], status)
		if status == constants.AffiliateProfileStatusActive {
			if err := store.UpdateProfileCommissionRate(profile.ID, ratePtr("22.5"), time.Now()); err != nil {
				t.Fatalf("set commission rate: %v", err)
			}
		}
		dashboard, err := svc.GetUserDashboard(user.ID)
		if err != nil {
			t.Fatalf("GetUserDashboard(%s): %v", status, err)
		}
		if !dashboard.Opened || dashboard.Status != status {
			t.Fatalf("status %s: opened=%v status=%q", status, dashboard.Opened, dashboard.Status)
		}
		if status == constants.AffiliateProfileStatusActive {
			if dashboard.CommissionRatePercent == nil || dashboard.CommissionRatePercent.String() != "22.50" {
				t.Fatalf("expected custom rate 22.50 on dashboard, got %+v", dashboard.CommissionRatePercent)
			}
		} else if dashboard.CommissionRatePercent != nil {
			t.Fatalf("expected nil custom rate on dashboard, got %+v", dashboard.CommissionRatePercent)
		}
	}
}

func TestUpdateAndBatchUpdateAffiliateProfileCommissionRate(t *testing.T) {
	svc, db, store := setupAffiliateServiceTest(t)
	if err := db.AutoMigrate(&affiliatedomain.Commission{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userA := createAffiliateTestUser(t, db, "rate-a@example.com")
	userB := createAffiliateTestUser(t, db, "rate-b@example.com")
	profileA := createAffiliateTestProfile(t, db, userA.ID, "RATEA001", constants.AffiliateProfileStatusActive)
	profileB := createAffiliateTestProfile(t, db, userB.ID, "RATEB001", constants.AffiliateProfileStatusActive)

	// 单条设置比例（含边界值 0 与 >100 校验）
	if _, err := svc.UpdateAffiliateProfileCommissionRate(profileA.ID, ratePtr("-1")); !errors.Is(err, affiliateapp.ErrCommissionRateInvalid) {
		t.Fatalf("negative rate: err=%v, want ErrCommissionRateInvalid", err)
	}
	if _, err := svc.UpdateAffiliateProfileCommissionRate(profileA.ID, ratePtr("100.01")); !errors.Is(err, affiliateapp.ErrCommissionRateInvalid) {
		t.Fatalf("over 100 rate: err=%v, want ErrCommissionRateInvalid", err)
	}
	updatedA, err := svc.UpdateAffiliateProfileCommissionRate(profileA.ID, ratePtr("25.5"))
	if err != nil || updatedA == nil || updatedA.CommissionRatePercent == nil || updatedA.CommissionRatePercent.String() != "25.50" {
		t.Fatalf("set rate 25.5 failed: profile=%+v err=%v", updatedA, err)
	}

	// 按 HasCustomRate 筛选列表
	onlyCustom := true
	onlyDefault := false
	customRows, customTotal, err := svc.ListAdminUsers(affiliateapp.AdminProfileListFilter{Page: 1, PageSize: 20, HasCustomRate: &onlyCustom})
	if err != nil || customTotal != 1 || len(customRows) != 1 || customRows[0].Profile.ID != profileA.ID {
		t.Fatalf("has_custom_rate=true: total=%d rows=%+v err=%v", customTotal, customRows, err)
	}
	defaultRows, defaultTotal, err := svc.ListAdminUsers(affiliateapp.AdminProfileListFilter{Page: 1, PageSize: 20, HasCustomRate: &onlyDefault})
	if err != nil || defaultTotal != 1 || len(defaultRows) != 1 || defaultRows[0].Profile.ID != profileB.ID {
		t.Fatalf("has_custom_rate=false: total=%d rows=%+v err=%v", defaultTotal, defaultRows, err)
	}

	// 单条清除为 nil（恢复默认规则）
	clearedA, err := svc.UpdateAffiliateProfileCommissionRate(profileA.ID, nil)
	if err != nil || clearedA == nil || clearedA.CommissionRatePercent != nil {
		t.Fatalf("clear rate failed: profile=%+v err=%v", clearedA, err)
	}

	// 批量设置比例为 0（不返佣）再批量恢复默认
	count, err := svc.BatchUpdateAffiliateProfileCommissionRate([]uint{profileA.ID, profileB.ID}, ratePtr("0"))
	if err != nil || count != 2 {
		t.Fatalf("batch set 0 failed: count=%d err=%v", count, err)
	}
	for _, id := range []uint{profileA.ID, profileB.ID} {
		reloaded, err := store.GetProfileByID(id)
		if err != nil || reloaded == nil || reloaded.CommissionRatePercent == nil || reloaded.CommissionRatePercent.String() != "0.00" {
			t.Fatalf("profile %d expected 0.00, got %+v err=%v", id, reloaded, err)
		}
	}
	count, err = svc.BatchUpdateAffiliateProfileCommissionRate([]uint{profileA.ID, profileB.ID}, nil)
	if err != nil || count != 2 {
		t.Fatalf("batch reset failed: count=%d err=%v", count, err)
	}
	for _, id := range []uint{profileA.ID, profileB.ID} {
		reloaded, err := store.GetProfileByID(id)
		if err != nil || reloaded == nil || reloaded.CommissionRatePercent != nil {
			t.Fatalf("profile %d expected nil after reset, got %+v err=%v", id, reloaded, err)
		}
	}
}

func TestSetUserAffiliateCommissionRateAutoOpensProfile(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)

	// 未开通返利的正常用户：自动开通并写入独立比例
	user := createAffiliateTestUser(t, db, "new-agent@example.com")
	if _, err := svc.SetUserAffiliateCommissionRate(user.ID, nil); !errors.Is(err, affiliateapp.ErrCommissionRateInvalid) {
		t.Fatalf("new user nil rate: err=%v, want ErrCommissionRateInvalid", err)
	}
	created, err := svc.SetUserAffiliateCommissionRate(user.ID, ratePtr("35"))
	if err != nil {
		t.Fatalf("SetUserAffiliateCommissionRate create failed: %v", err)
	}
	if created == nil || created.UserID != user.ID || created.Status != constants.AffiliateProfileStatusActive || created.AffiliateCode == "" {
		t.Fatalf("unexpected auto-opened profile: %+v", created)
	}
	if created.CommissionRatePercent == nil || created.CommissionRatePercent.String() != "35.00" {
		t.Fatalf("expected rate 35.00, got %+v", created.CommissionRatePercent)
	}

	// 已开通返利的用户：更新为新比例，再传 nil 恢复默认
	updated, err := svc.SetUserAffiliateCommissionRate(user.ID, ratePtr("12.75"))
	if err != nil || updated == nil || updated.ID != created.ID || updated.CommissionRatePercent == nil || updated.CommissionRatePercent.String() != "12.75" {
		t.Fatalf("update existing user rate failed: %+v err=%v", updated, err)
	}
	cleared, err := svc.SetUserAffiliateCommissionRate(user.ID, nil)
	if err != nil || cleared == nil || cleared.CommissionRatePercent != nil {
		t.Fatalf("clear existing user rate failed: %+v err=%v", cleared, err)
	}

	// 禁用用户不能自动开通
	disabledUser := createAffiliateTestUser(t, db, "disabled-agent@example.com")
	if err := db.Model(&disabledUser).Update("status", constants.UserStatusDisabled).Error; err != nil {
		t.Fatalf("disable user: %v", err)
	}
	if _, err := svc.SetUserAffiliateCommissionRate(disabledUser.ID, ratePtr("20")); !errors.Is(err, affiliateapp.ErrUserDisabled) {
		t.Fatalf("disabled user: err=%v, want ErrUserDisabled", err)
	}

	// 不存在的用户返回 ErrNotFound
	if _, err := svc.SetUserAffiliateCommissionRate(999999, ratePtr("20")); !errors.Is(err, affiliateapp.ErrNotFound) {
		t.Fatalf("missing user: err=%v, want ErrNotFound", err)
	}
}

// 停用的推广账号不能提现，且不能因此冻结或消耗已有的可提现佣金；启用账号作为对照必须成功。
func TestApplyWithdrawRejectsDisabledProfile(t *testing.T) {
	svc, db, _ := setupAffiliateServiceTest(t)
	if err := db.AutoMigrate(&affiliatedomain.Commission{}, &affiliatedomain.WithdrawRequest{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	seed := func(email, code, status string, orderID uint) (userID uint, commissionID uint) {
		user := createAffiliateTestUser(t, db, email)
		profile := createAffiliateTestProfile(t, db, user.ID, code, status)
		commission := affiliatedomain.Commission{
			AffiliateProfileID: profile.ID, OrderID: orderID, CommissionType: constants.AffiliateCommissionTypeOrder,
			CommissionAmount: money.FromDecimal(decimal.NewFromInt(50)),
			Status:           constants.AffiliateCommissionStatusAvailable,
		}
		if err := db.Create(&commission).Error; err != nil {
			t.Fatalf("seed commission: %v", err)
		}
		return user.ID, commission.ID
	}
	input := affiliateapp.WithdrawApplyInput{Amount: decimal.NewFromInt(10), Channel: "usdt", Account: "acct"}

	disabledUser, disabledCommission := seed("disabled-w@example.com", "WDDIS001", constants.AffiliateProfileStatusDisabled, 1)
	if _, err := svc.ApplyWithdraw(disabledUser, input); !errors.Is(err, affiliateapp.ErrNotOpened) {
		t.Fatalf("disabled profile withdraw: err=%v, want ErrNotOpened", err)
	}
	var locked affiliatedomain.Commission
	if err := db.First(&locked, disabledCommission).Error; err != nil {
		t.Fatalf("reload commission: %v", err)
	}
	if locked.WithdrawRequestID != nil || locked.Status != constants.AffiliateCommissionStatusAvailable || locked.CommissionAmount.String() != "50.00" {
		t.Fatalf("disabled withdraw must leave commission untouched: %+v", locked)
	}
	var requests int64
	if err := db.Model(&affiliatedomain.WithdrawRequest{}).Count(&requests).Error; err != nil || requests != 0 {
		t.Fatalf("disabled withdraw created %d requests (err=%v)", requests, err)
	}

	activeUser, _ := seed("active-w@example.com", "WDACT001", constants.AffiliateProfileStatusActive, 2)
	if _, err := svc.ApplyWithdraw(activeUser, input); err != nil {
		t.Fatalf("active profile withdraw should succeed: %v", err)
	}
}

func setupAffiliateServiceTest(t *testing.T) (*affiliateapp.Service, *gorm.DB, affiliatecontract.Store) {
	t.Helper()

	dsn := fmt.Sprintf("file:affiliate_service_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	if err := db.AutoMigrate(&userdomain.User{}, &affiliatedomain.Profile{}, &affiliatedomain.Click{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	settingRepo := memorysettings.New()
	settingSvc := settingsapp.NewService(settingRepo)
	if _, err := settingSvc.UpdateAffiliateSetting(settingsintegration.AffiliateSetting{
		Enabled:        true,
		CommissionRate: 20,
	}); err != nil {
		t.Fatalf("init affiliate setting failed: %v", err)
	}

	affiliateRepo := affiliategormstore.New(db)
	return affiliateapp.NewService(affiliateRepo, userstore.New(db), nil, nil, nil, settingSvc), db, affiliateRepo
}

func createAffiliateTestUser(t *testing.T, db *gorm.DB, email string) userdomain.User {
	t.Helper()

	row := userdomain.User{
		Email:        email,
		PasswordHash: "hash",
		DisplayName:  "tester",
		Status:       constants.UserStatusActive,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	return row
}

func createAffiliateTestProfile(t *testing.T, db *gorm.DB, userID uint, code, status string) affiliatedomain.Profile {
	t.Helper()

	row := affiliatedomain.Profile{
		UserID:        userID,
		AffiliateCode: code,
		Status:        status,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create affiliate profile failed: %v", err)
	}
	return row
}

func createAffiliateTestClick(t *testing.T, db *gorm.DB, profileID uint, visitorKey string, createdAt time.Time) {
	t.Helper()

	row := affiliatedomain.Click{
		AffiliateProfileID: profileID,
		VisitorKey:         visitorKey,
		LandingPath:        "/",
		CreatedAt:          createdAt,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create affiliate click failed: %v", err)
	}
}
