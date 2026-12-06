package main

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
)

func handleQuotaIdentifier() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"identifier": providerID,
	})
}

func handleQuotaDescribe() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"supported_providers": []string{providerID, "factory-anthropic"},
		"display_name":        "Factory Droid",
		"supports_reset":      false,
	})
}

func handleQuotaFetch(reqBytes []byte) ([]byte, bool) {
	var req struct {
		AuthIndex      string `json:"auth_index"`
		AuthID         string `json:"auth_id"`
		StorageJSON    []byte `json:"storage_json"`
		HostCallbackID string `json:"host_callback_id"`
	}
	if err := json.Unmarshal(reqBytes, &req); err != nil {
		return errorEnvelope("invalid_request", err.Error(), http.StatusBadRequest), false
	}

	var cfg factoryAuthFile
	if len(req.StorageJSON) > 0 {
		_ = json.Unmarshal(req.StorageJSON, &cfg)
	}
	if cfg.APIKey == "" && cfg.AccessToken == "" && cfg.RefreshToken == "" && cfg.Source == "" && strings.TrimSpace(req.AuthIndex) != "" {
		if got, errGet := hostAuthGet(strings.TrimSpace(req.AuthIndex)); errGet == nil && len(got.JSON) > 0 {
			_ = json.Unmarshal(got.JSON, &cfg)
		}
	}
	creds, updatedCfg, errCred := resolveCredentials(cfg, req.HostCallbackID)
	if errCred != nil {
		return errorEnvelope("authentication_error", errCred.Error(), http.StatusUnauthorized), false
	}
	persistRotatedAuthIfNeeded(req.AuthID, updatedCfg)

	limits, errFetch := fetchFactoryBillingLimits(req.HostCallbackID, creds)
	if errFetch != nil {
		return errorEnvelope("quota_fetch_failed", errFetch.Error(), http.StatusBadGateway), false
	}

	return okEnvelope(buildQuotaFetchResponse(limits))
}

func handleQuotaReset() ([]byte, bool) {
	return okEnvelope(map[string]any{
		"success": false,
		"message": "Factory Droid quota resets automatically per billing window.",
	})
}

func buildQuotaFetchResponse(limits *factoryBillingLimits) map[string]any {
	// The management panel shows tierName before plan, so both carry the
	// subscription state; overage preference goes into Droid Core's displayName
	// because pluginapi.QuotaGroup only preserves displayName and buckets.
	plan := "Inactive"
	if limits != nil && limits.HasActiveSubscription {
		plan = "Factory Subscription"
	}
	overage := ""
	if limits != nil {
		switch strings.TrimSpace(limits.OveragePreference) {
		case "droidCore":
			overage = "Droid Core"
		case "extraUsage":
			overage = "Extra Usage"
		default:
			overage = strings.TrimSpace(limits.OveragePreference)
		}
	}

	resp := map[string]any{
		"subscription": map[string]any{
			"plan":     plan,
			"tierName": plan,
		},
	}

	if limits != nil && (limits.ExtraUsageAllowed || limits.ExtraUsageBalanceCents > 0) {
		resp["summary"] = []map[string]any{
			{
				"key":      "extra_usage_balance",
				"label":    "Extra Usage Balance",
				"value":    float64(limits.ExtraUsageBalanceCents) / 100.0,
				"format":   "currency",
				"currency": "USD",
			},
		}
	}

	groups := make([]map[string]any, 0, 2)
	if limits != nil && limits.Limits != nil {
		if stdBuckets := buildLimitTierBuckets(limits.Limits.Standard); len(stdBuckets) > 0 {
			groups = append(groups, map[string]any{
				"displayName": "Standard",
				"buckets":     stdBuckets,
			})
		}
		if coreBuckets := buildLimitTierBuckets(limits.Limits.Core); len(coreBuckets) > 0 {
			coreName := "Droid Core"
			if overage != "" {
				coreName = "Droid Core (Overage: " + overage + ")"
			}
			groups = append(groups, map[string]any{
				"displayName": coreName,
				"buckets":     coreBuckets,
			})
		}
	}
	resp["groups"] = groups
	return resp
}

func buildLimitTierBuckets(tier *factoryLimitTier) []map[string]any {
	if tier == nil {
		return nil
	}
	// pluginapi.QuotaBucket only preserves window, remainingFraction, resetTime,
	// and description (not displayName). The management panel uses window for
	// ordering (5h, weekly, monthly) and falls back to description for the row
	// label while displaying the remaining percentage beside it.
	type namedWindow struct {
		window string
		label  string
		win    *factoryLimitWindow
	}
	windows := []namedWindow{
		{window: "5h", label: "5-hour", win: tier.FiveHour},
		{window: "weekly", label: "Weekly", win: tier.Weekly},
		{window: "monthly", label: "Monthly", win: tier.Monthly},
	}
	buckets := make([]map[string]any, 0, len(windows))
	for _, item := range windows {
		if item.win == nil {
			continue
		}
		used := math.Max(0, math.Min(100, item.win.UsedPercent))
		remaining := math.Round((100.0-used)*100) / 10000.0
		description := item.label
		reset := strings.TrimSpace(item.win.WindowEnd)
		if reset == "" {
			description += " (not started)"
		}
		bucket := map[string]any{
			"window":            item.window,
			"remainingFraction": remaining,
			"description":       description,
		}
		if reset != "" {
			bucket["resetTime"] = reset
		}
		buckets = append(buckets, bucket)
	}
	return buckets
}
