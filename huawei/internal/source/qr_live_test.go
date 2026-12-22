//go:build live

package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"os"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
)

func TestLiveQRChallenge(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI_QR") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI_QR=1 for live Huawei QR tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	c := NewCloud(auth.Session{}, nil)
	q, e := c.StartQRLogin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	t.Log(q.IDBaseURL, len(q.QRContent), time.Until(q.ExpiresAt))
	pending := false
	_, _, e = c.WaitQRLogin(ctx, q, func(st QRStatus) { pending = st == QRPending; cancel() })
	if !pending || !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}

// Does not start a QR challenge or require a logged-in account.
func TestLiveCommonParam(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI_QR") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI_QR=1 for live Huawei QR tests")
	}
	jar, _ := cookiejar.New(nil)
	if err := initCloudHome(t.Context(), &http.Client{Jar: jar, Timeout: 20 * time.Second}); err != nil {
		t.Fatal(err)
	}
}
