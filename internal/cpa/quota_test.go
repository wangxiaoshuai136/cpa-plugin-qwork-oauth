package cpa

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginapi"
)

func TestQuotaFetchWalletShares(t *testing.T) {
	testCases := []struct {
		name         string
		account      string
		wallets      string
		walletStatus int
		want         []pluginapi.QuotaMetric
	}{
		{
			name:    "free plan shows both shares and account balance without total capacity",
			account: `{"data":{"quota":{"remaining":2075.1254,"total":null,"used":null}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":100},"longterm_credits":{"total_balance":1975.1254},"daily_credits":{"total_balance":0}}}`,
			want: []pluginapi.QuotaMetric{
				{Key: "monthly", Label: "月度额度", Value: 100, Unit: "积分 · 占两档余额 4.82%", Format: "number"},
				{Key: "longterm", Label: "长期额度", Value: 1975.13, Unit: "积分 · 占两档余额 95.18%", Format: "number"},
				{Key: "remaining", Label: "可用总额", Value: 2075.13, Unit: "积分", Format: "number"},
				{Key: "daily", Label: "每日额度", Value: 0, Unit: "积分", Format: "number"},
			},
		},
		{
			name:    "known zero is distinct from missing",
			account: `{"data":{"quota":{"remaining":100,"total":150}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":0},"longterm_credits":{"total_balance":100}}}`,
			want: []pluginapi.QuotaMetric{
				{Key: "monthly", Label: "月度额度", Value: 0, Unit: "积分 · 占两档余额 0.00%", Format: "number"},
				{Key: "longterm", Label: "长期额度", Value: 100, Unit: "积分 · 占两档余额 100.00%", Format: "number"},
				{Key: "remaining", Label: "可用总额", Value: 100, Unit: "积分", Format: "number"},
				{Key: "total", Label: "总额度", Value: 150, Unit: "积分", Format: "number"},
			},
		},
		{
			name:    "zero denominator has no percentage",
			account: `{"data":{"quota":{"remaining":0}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":0},"longterm_credits":{"total_balance":0}}}`,
			want: []pluginapi.QuotaMetric{
				{Key: "monthly", Label: "月度额度", Value: 0, Unit: "积分", Format: "number"},
				{Key: "longterm", Label: "长期额度", Value: 0, Unit: "积分", Format: "number"},
				{Key: "remaining", Label: "可用总额", Value: 0, Unit: "积分", Format: "number"},
			},
		},
		{
			name:    "missing wallet has no percentage",
			account: `{"data":{"quota":{}}}`,
			wallets: `{"data":{"monthly_credits":{"total_balance":null},"longterm_credits":{"total_balance":10}}}`,
			want: []pluginapi.QuotaMetric{
				{Key: "longterm", Label: "长期额度", Value: 10, Unit: "积分", Format: "number"},
			},
		},
		{
			name:         "wallet request failure preserves account balance",
			account:      `{"data":{"quota":{"remaining":30}}}`,
			walletStatus: http.StatusBadGateway,
			want: []pluginapi.QuotaMetric{
				{Key: "remaining", Label: "可用总额", Value: 30, Unit: "积分", Format: "number"},
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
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
			if len(quota.Groups) != 0 || !reflect.DeepEqual(quota.Summary, testCase.want) {
				t.Fatalf("unexpected quota: %+v; want metrics %+v", quota, testCase.want)
			}
		})
	}
}
