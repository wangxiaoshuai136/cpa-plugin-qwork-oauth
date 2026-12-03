package cpa

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"

	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginapi"
)

type accountContext struct {
	Data struct {
		Plan struct {
			Name       string `json:"name"`
			IsPersonal bool   `json:"is_personal_version"`
		} `json:"plan"`
		Quota struct {
			Remaining *float64 `json:"remaining"`
			Total     *float64 `json:"total"`
		} `json:"quota"`
	} `json:"data"`
}

type walletBalance struct {
	TotalBalance *float64 `json:"total_balance"`
}

type walletsResponse struct {
	Data struct {
		DailyCredits    walletBalance `json:"daily_credits"`
		LongtermCredits walletBalance `json:"longterm_credits"`
		MonthlyCredits  walletBalance `json:"monthly_credits"`
	} `json:"data"`
}

func fetchJSON(p *Plugin, cred *credential, url string, out any) error {
	req, err := http.NewRequestWithContext(p.ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bearer "+cred.token)
	req.Header.Set("accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func fetchQuotaData(p *Plugin, cred *credential) (accountContext, walletsResponse, error) {
	var acct accountContext
	var wallets walletsResponse
	if err := fetchJSON(p, cred, cred.origin+"/api/v1/adapter/user/account-context?include=user,plan,quota", &acct); err != nil {
		return acct, wallets, fmt.Errorf("查询账户失败: %w", err)
	}
	if err := fetchJSON(p, cred, cred.origin+"/api/v1/adapter/user/wallets", &wallets); err != nil {
		return acct, walletsResponse{}, nil
	}
	return acct, wallets, nil
}

func (p *Plugin) handleQuotaIdentifier() (any, error) {
	return rpcIdentifierResponse{Identifier: ProviderID, Identifiers: []string{ProviderID}, CredentialProviders: []string{ProviderID}}, nil
}

func (p *Plugin) handleQuotaDescribe() (any, error) {
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: []string{ProviderID},
		DisplayName:        "千问办公额度",
		SupportsReset:      false,
	}, nil
}

func (p *Plugin) handleQuotaFetch(raw []byte) (any, error) {
	var req pluginapi.QuotaFetchRequest
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &req)
	}
	cred, err := credentialFromStorage(req.StorageJSON, p.Config())
	if err != nil {
		return nil, fmt.Errorf("凭据不可用: %w", err)
	}
	acct, wallets, err := fetchQuotaData(p, cred)
	if err != nil {
		return nil, err
	}
	planName := acct.Data.Plan.Name
	if planName == "" {
		planName = "千问办公"
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{Plan: planName, TierName: planName},
		Summary:      quotaSummary(acct, wallets),
		Groups:       quotaGroups(req.AuthID, wallets),
	}, nil
}

func quotaSummary(acct accountContext, wallets walletsResponse) []pluginapi.QuotaMetric {
	summary := make([]pluginapi.QuotaMetric, 0, 3)
	appendPoints := func(key, label string, balance *float64) {
		if balance == nil {
			return
		}
		summary = append(summary, pluginapi.QuotaMetric{
			Key: key, Label: label, Value: math.Round(*balance*100) / 100, Unit: "积分", Format: "number",
		})
	}
	appendPoints("remaining", "可用总额", acct.Data.Quota.Remaining)
	appendPoints("total", "总额度", acct.Data.Quota.Total)
	appendPoints("daily", "每日额度", wallets.Data.DailyCredits.TotalBalance)
	return summary
}

func walletRemaining(authID string, wallets walletsResponse) (monthly, other *float64) {
	monthlyBalance := wallets.Data.MonthlyCredits.TotalBalance
	otherBalance := wallets.Data.LongtermCredits.TotalBalance
	if monthlyBalance == nil || otherBalance == nil {
		return nil, nil
	}
	baseline := loadBaseline()
	monthlyPeak := peakOf(baseline, authID+":月度", *monthlyBalance)
	otherPeak := peakOf(baseline, authID+":长期", *otherBalance)
	monthlyValue := fraction(*monthlyBalance, monthlyPeak)
	otherValue := fraction(*otherBalance, otherPeak)
	raw, _ := json.MarshalIndent(baseline, "", "  ")
	_ = os.WriteFile(baselinePath(), raw, 0o644)
	return &monthlyValue, &otherValue
}

func quotaGroups(authID string, wallets walletsResponse) []pluginapi.QuotaGroup {
	monthlyRemaining, otherRemaining := walletRemaining(authID, wallets)
	if monthlyRemaining == nil || otherRemaining == nil {
		return nil
	}
	monthlyBalance := wallets.Data.MonthlyCredits.TotalBalance
	otherBalance := wallets.Data.LongtermCredits.TotalBalance
	buckets := []pluginapi.QuotaBucket{
		{
			Window:            "每月订阅积分",
			RemainingFraction: *monthlyRemaining,
			Description:       fmt.Sprintf("余额 %.2f 积分 · 剩余约 %.0f%%（按观察峰值估算）", *monthlyBalance, *monthlyRemaining*100),
		},
		{
			Window:            "其他积分",
			RemainingFraction: *otherRemaining,
			Description:       fmt.Sprintf("余额 %.2f 积分 · 剩余约 %.0f%%（按观察峰值估算）", *otherBalance, *otherRemaining*100),
		},
	}
	return []pluginapi.QuotaGroup{{DisplayName: "额度档位", Buckets: buckets}}
}

type baselineFile struct {
	Peaks map[string]float64 `json:"peaks"`
}

func baselinePath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "cpa-plugin-qwenwork")
	_ = os.MkdirAll(dir, 0o755)
	return filepath.Join(dir, "quota-baseline.json")
}

func loadBaseline() baselineFile {
	baseline := baselineFile{Peaks: map[string]float64{}}
	if raw, err := os.ReadFile(baselinePath()); err == nil {
		_ = json.Unmarshal(raw, &baseline)
	}
	if baseline.Peaks == nil {
		baseline.Peaks = map[string]float64{}
	}
	return baseline
}

func peakOf(baseline baselineFile, key string, value float64) float64 {
	peak := baseline.Peaks[key]
	if value > peak {
		peak = value
	}
	baseline.Peaks[key] = peak
	return peak
}

func fraction(value, peak float64) float64 {
	if peak <= 0 {
		return 0
	}
	remaining := value / peak
	if remaining < 0 {
		remaining = 0
	}
	if remaining > 1 {
		remaining = 1
	}
	return math.Round(remaining*10000) / 10000
}
