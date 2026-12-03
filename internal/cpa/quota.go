package cpa

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"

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
		Groups:       quotaGroups(wallets),
	}, nil
}

func walletQuotaShares(wallets walletsResponse) (monthly, other *float64) {
	monthlyBalance := wallets.Data.MonthlyCredits.TotalBalance
	otherBalance := wallets.Data.LongtermCredits.TotalBalance
	if monthlyBalance == nil || otherBalance == nil || *monthlyBalance < 0 || *otherBalance < 0 {
		return nil, nil
	}
	twoTierBalance := *monthlyBalance + *otherBalance
	if twoTierBalance <= 0 {
		return nil, nil
	}
	monthlyBasisPoints := math.Round(*monthlyBalance / twoTierBalance * 10000)
	monthlyShare := monthlyBasisPoints / 100
	otherShare := (10000 - monthlyBasisPoints) / 100
	return &monthlyShare, &otherShare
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

func quotaGroups(wallets walletsResponse) []pluginapi.QuotaGroup {
	monthlyShare, otherShare := walletQuotaShares(wallets)
	if monthlyShare == nil || otherShare == nil {
		return nil
	}
	monthlyBalance := wallets.Data.MonthlyCredits.TotalBalance
	otherBalance := wallets.Data.LongtermCredits.TotalBalance
	monthlyPercent := math.Round(*monthlyShare)
	otherPercent := 100 - monthlyPercent
	buckets := []pluginapi.QuotaBucket{
		{
			Window:            "每月订阅积分",
			RemainingFraction: monthlyPercent / 100,
			Description:       fmt.Sprintf("余额 %.2f 积分 · 占两档余额 %.0f%%", *monthlyBalance, monthlyPercent),
		},
		{
			Window:            "其他积分",
			RemainingFraction: otherPercent / 100,
			Description:       fmt.Sprintf("余额 %.2f 积分 · 占两档余额 %.0f%%", *otherBalance, otherPercent),
		},
	}
	return []pluginapi.QuotaGroup{{DisplayName: "额度档位", Buckets: buckets}}
}
