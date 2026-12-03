package cpa

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginapi"
)

type quotaBucketExpectation struct {
	window      string
	description string
	fraction    float64
}

func TestQuotaFetchWalletShares(t *testing.T) {
	testCases := []struct {
		name         string
		account      string
		wallets      string
		walletStatus int
		wantSummary  []pluginapi.QuotaMetric
		wantBuckets  []quotaBucketExpectation
	}{
		{
			name:    "free plan shows progress buckets and account balance without total capacity",
			account: `{"data":{"quota":{"remaining":2075.1254,"total":null,"used":null}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":100},"longterm_credits":{"total_balance":1975.1254},"daily_credits":{"total_balance":0}}}`,
			wantSummary: []pluginapi.QuotaMetric{
				{Key: "remaining", Label: "可用总额", Value: 2075.13, Unit: "积分", Format: "number"},
				{Key: "daily", Label: "每日额度", Value: 0, Unit: "积分", Format: "number"},
			},
			wantBuckets: []quotaBucketExpectation{
				{window: "每月订阅积分", description: "余额 100.00 积分 · 剩余约 100%（按观察峰值估算）", fraction: 1},
				{window: "其他积分", description: "余额 1975.13 积分 · 剩余约 99%（按观察峰值估算）", fraction: 0.9876},
			},
		},
		{
			name:    "known zero still has a zero progress bucket",
			account: `{"data":{"quota":{"remaining":100,"total":150}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":0},"longterm_credits":{"total_balance":100}}}`,
			wantSummary: []pluginapi.QuotaMetric{
				{Key: "remaining", Label: "可用总额", Value: 100, Unit: "积分", Format: "number"},
				{Key: "total", Label: "总额度", Value: 150, Unit: "积分", Format: "number"},
			},
			wantBuckets: []quotaBucketExpectation{
				{window: "每月订阅积分", description: "余额 0.00 积分 · 剩余约 0%（按观察峰值估算）", fraction: 0},
				{window: "其他积分", description: "余额 100.00 积分 · 剩余约 5%（按观察峰值估算）", fraction: 0.05},
			},
		},
		{
			name:    "zero balances still show zero progress buckets",
			account: `{"data":{"quota":{"remaining":0}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":0},"longterm_credits":{"total_balance":0}}}`,
			wantSummary: []pluginapi.QuotaMetric{
				{Key: "remaining", Label: "可用总额", Value: 0, Unit: "积分", Format: "number"},
			},
			wantBuckets: []quotaBucketExpectation{
				{window: "每月订阅积分", description: "余额 0.00 积分 · 剩余约 0%（按观察峰值估算）", fraction: 0},
				{window: "其他积分", description: "余额 0.00 积分 · 剩余约 0%（按观察峰值估算）", fraction: 0},
			},
		},
		{
			name:        "missing wallet has no progress buckets",
			account:     `{"data":{"quota":{}}}`,
			wallets:     `{"data":{"monthly_credits":{"total_balance":null},"longterm_credits":{"total_balance":10}}}`,
			wantSummary: []pluginapi.QuotaMetric{},
		},
		{
			name:         "wallet request failure preserves account balance",
			account:      `{"data":{"quota":{"remaining":30}}}`,
			walletStatus: http.StatusBadGateway,
			wantSummary: []pluginapi.QuotaMetric{
				{Key: "remaining", Label: "可用总额", Value: 30, Unit: "积分", Format: "number"},
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			t.Setenv("LOCALAPPDATA", cacheDir)
			t.Setenv("XDG_CACHE_HOME", cacheDir)
			t.Setenv("HOME", cacheDir)
			baselineDir := filepath.Join(cacheDir, "cpa-plugin-qwenwork")
			if err := os.MkdirAll(baselineDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(baselineDir, "quota-baseline.json"), []byte(`{"peaks":{"fixture:月度":100,"fixture:长期":2000}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/api/v1/adapter/user/account-context":
					_, _ = io.WriteString(writer, testCase.account)
				case "/api/v1/adapter/user/wallets":
					if testCase.walletStatus != 0 {
						writer.WriteHeader(testCase.walletStatus)
					}
					_, _ = io.WriteString(writer, testCase.wallets)
				default:
					t.Errorf("unexpected upstream path %q", request.URL.Path)
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()
			storage, err := json.Marshal(credentialFile{Token: "fixture", Origin: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(pluginapi.QuotaFetchRequest{AuthID: "fixture", StorageJSON: storage})
			if err != nil {
				t.Fatal(err)
			}
			result, err := NewPlugin(nil).handleQuotaFetch(raw)
			if err != nil {
				t.Fatal(err)
			}
			quota := result.(pluginapi.QuotaFetchResponse)
			if !reflect.DeepEqual(quota.Summary, testCase.wantSummary) {
				t.Fatalf("unexpected summary: %+v; want %+v", quota.Summary, testCase.wantSummary)
			}
			if len(testCase.wantBuckets) == 0 {
				if len(quota.Groups) != 0 {
					t.Fatalf("unexpected quota groups: %+v", quota.Groups)
				}
				return
			}
			if len(quota.Groups) != 1 || quota.Groups[0].DisplayName != "额度档位" || len(quota.Groups[0].Buckets) != len(testCase.wantBuckets) {
				t.Fatalf("unexpected quota groups: %+v", quota.Groups)
			}
			for index, want := range testCase.wantBuckets {
				bucket := quota.Groups[0].Buckets[index]
				if bucket.Window != want.window || bucket.Description != want.description || math.Abs(bucket.RemainingFraction-want.fraction) > 1e-9 {
					t.Fatalf("bucket %d = %+v; want %+v", index, bucket, want)
				}
			}
		})
	}
}
