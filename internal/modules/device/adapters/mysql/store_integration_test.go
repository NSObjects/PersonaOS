package mysql_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	devicemysql "github.com/NSObjects/PersonaOS/internal/modules/device/adapters/mysql"
	"github.com/NSObjects/PersonaOS/internal/modules/device/domain"
	"github.com/NSObjects/PersonaOS/internal/modules/device/usecase"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func integrationStore(t *testing.T) (*gorm.DB, *usecase.Usecase) {
	t.Helper()
	dsn := os.Getenv("PERSONAOS_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("PERSONAOS_TEST_MYSQL_DSN must be set for MySQL integration tests")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		t.Fatalf("invalid MySQL integration DSN: %v", err)
	}
	db, err := gorm.Open(gormmysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	})
	store, err := devicemysql.NewStore(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return db, usecase.New(store, func(_ context.Context, id int64) error {
		if id != 11 && id != 12 {
			return apperr.NewNotFound("device type")
		}
		return nil
	})
}

func assertDeviceError(t *testing.T, err error, code int) {
	t.Helper()
	app, ok := apperr.Parse(err)
	if !ok || app.Code() != code {
		t.Fatalf("expected application code %d, got %v", code, err)
	}
}

func TestDeviceCredentialMySQLLifecycle(t *testing.T) {
	db, uc := integrationStore(t)
	ctx := t.Context()
	_, nonce, err := domain.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	mac := fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", nonce[0], nonce[1], nonce[2], nonce[3], nonce[4])
	first, err := uc.Provision(ctx, 11, mac)
	if err != nil {
		t.Fatal(err)
	}
	id := first.Device.ID
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM device_instances WHERE id = ?", id).Error; err != nil {
			t.Error(err)
		}
	})
	assertBoundDevice(t, uc, ctx, mac, first.Token, id, 11)
	_, err = uc.Provision(ctx, 11, mac)
	assertDeviceError(t, err, apperr.ErrConflict)
	_, err = uc.Reissue(ctx, id, 12)
	assertDeviceError(t, err, apperr.ErrConflict)
	if err := uc.Revoke(ctx, id); err != nil {
		t.Fatal(err)
	}
	_, err = uc.Authenticate(ctx, mac, first.Token)
	assertDeviceError(t, err, apperr.ErrUnauthorized)
	_, err = uc.Reissue(ctx, id, 99)
	assertDeviceError(t, err, apperr.ErrNotFound)
	second := concurrentReissue(t, uc, ctx, id)
	if second.Token == first.Token {
		t.Fatal("credential did not rotate")
	}
	assertBoundDevice(t, uc, ctx, mac, second.Token, id, 12)
	_, err = uc.Authenticate(ctx, mac, first.Token)
	assertDeviceError(t, err, apperr.ErrUnauthorized)
}

func assertBoundDevice(t *testing.T, uc *usecase.Usecase, ctx context.Context, mac, token string, id, typeID int64) {
	t.Helper()
	device, err := uc.Authenticate(ctx, mac, token)
	if err != nil || device.ID != id || device.DeviceTypeID != typeID || device.TokenHash != ([32]byte{}) {
		t.Fatalf("unexpected device binding or exposed digest: %v", err)
	}
}

func concurrentReissue(t *testing.T, uc *usecase.Usecase, ctx context.Context, id int64) usecase.Provisioned {
	t.Helper()
	type result struct {
		device usecase.Provisioned
		err    error
	}
	results := make(chan result, 2)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			device, err := uc.Reissue(ctx, id, 12)
			results <- result{device: device, err: err}
		})
	}
	workers.Wait()
	close(results)
	var winner usecase.Provisioned
	count := 0
	for result := range results {
		if result.err != nil {
			assertDeviceError(t, result.err, apperr.ErrConflict)
			continue
		}
		winner = result.device
		count++
	}
	if count != 1 {
		t.Fatalf("successful reissues = %d, want 1", count)
	}
	return winner
}
