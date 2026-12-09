package plugin

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

func (a *App) collectCodexAccounts() ([]CodexAccountView, []CodexCredential, []string, error) {
	entries, err := a.listHostAuthFiles()
	if err != nil {
		return nil, nil, nil, err
	}
	modelsByAuth, _ := a.listHostAuthModels()
	now := time.Now().UTC()

	views := make([]CodexAccountView, 0)
	creds := make([]CodexCredential, 0)
	modelSet := make(map[string]struct{})
	modelList := make([]string, 0)
	addModel := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" {
			return
		}
		if _, exists := modelSet[m]; !exists {
			modelSet[m] = struct{}{}
			modelList = append(modelList, m)
		}
	}

	for _, entry := range entries {
		if !IsCodexAuth(entry) {
			continue
		}
		health, reason := ClassifyCodexAuth(entry, now)
		email := normalizeEmail(entry.Email)
		if email == "" {
			email = strings.TrimSpace(entry.Name)
		}

		planType := ""
		accountID := ""
		accessToken := ""
		expiresAtStr := ""
		tokenExpired := false

		if _, data, errGet := a.getHostAuthFile(entry.AuthIndex); errGet == nil {
			planType = firstNonEmptyString(data["plan_type"], data["chatgpt_plan_type"])
			accountID = firstNonEmptyString(data["account_id"], data["chatgpt_account_id"])
			accessToken = firstNonEmptyString(data["access_token"])
			expiresAtStr = firstNonEmptyString(data["expired"], data["expires_at"])
			if expiresAtStr != "" {
				if ts, errParse := time.Parse(time.RFC3339, expiresAtStr); errParse == nil {
					tokenExpired = now.After(ts)
				}
			}
		}

		accModels := modelsByAuth[entry.AuthIndex]
		for _, m := range accModels {
			addModel(m)
		}

		views = append(views, CodexAccountView{
			AuthIndex:      entry.AuthIndex,
			ID:             entry.ID,
			Name:           entry.Name,
			Email:          email,
			PlanType:       planType,
			AccountID:      accountID,
			CPAStatus:      entry.Status,
			StatusMessage:  entry.StatusMessage,
			Disabled:       entry.Disabled,
			Unavailable:    entry.Unavailable,
			Health:         health,
			HealthReason:   reason,
			HasToken:       accessToken != "",
			TokenExpired:   tokenExpired,
			TokenExpiresAt: expiresAtStr,
			LastRefresh:    entry.LastRefresh,
			NextRetryAfter: entry.NextRetryAfter,
			Models:         accModels,
		})

		creds = append(creds, CodexCredential{
			AuthIndex:      entry.AuthIndex,
			ID:             entry.ID,
			Name:           entry.Name,
			Email:          email,
			PlanType:       planType,
			AccountID:      accountID,
			Health:         health,
			AccessToken:    accessToken,
			TokenExpired:   tokenExpired,
			TokenExpiresAt: expiresAtStr,
		})
	}

	// Sort accounts stably: active first, then cooling, then others; then by email/name.
	healthOrder := map[HealthState]int{
		HealthActive:      0,
		HealthCooling:     1,
		HealthNeedsReauth: 2,
		HealthDisabled:    3,
		HealthDeactivated: 4,
	}
	orderIdx := make([]int, len(views))
	for i := range orderIdx {
		orderIdx[i] = i
	}
	sort.SliceStable(orderIdx, func(i, j int) bool {
		aView, bView := views[orderIdx[i]], views[orderIdx[j]]
		oa, ob := healthOrder[aView.Health], healthOrder[bView.Health]
		if oa != ob {
			return oa < ob
		}
		if aView.Email != bView.Email {
			return aView.Email < bView.Email
		}
		return aView.Name < bView.Name
	})

	sortedViews := make([]CodexAccountView, len(views))
	sortedCreds := make([]CodexCredential, len(creds))
	for dst, src := range orderIdx {
		sortedViews[dst] = views[src]
		sortedCreds[dst] = creds[src]
	}

	// Merge upstream scanned models (if available) and fallback defaults so the picker always stays fresh.
	if scan := a.store.GetModelsScan(); scan != nil {
		for _, r := range scan.Results {
			for _, m := range r.Models {
				addModel(m.Slug)
			}
		}
	}
	for _, m := range FallbackCodexModels {
		addModel(m)
	}

	return sortedViews, sortedCreds, modelList, nil
}

func (a *App) ActiveRunSnapshot() *ProbeRun {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.activeRun == nil {
		return nil
	}
	cp := cloneRun(*a.activeRun)
	return &cp
}

func (a *App) StartProbeRun(req ProbeRequest) (ProbeRun, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return ProbeRun{}, fmt.Errorf("请选择或输入要测试的模型名称")
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return ProbeRun{}, fmt.Errorf("请输入要发送的测试消息")
	}
	effort, ok := NormalizeReasoningEffort(req.ReasoningEffort)
	if !ok {
		return ProbeRun{}, fmt.Errorf("不支持的思考强度: %q", req.ReasoningEffort)
	}

	cfg := a.effectiveConfig()
	instructions := strings.TrimSpace(req.Instructions)
	if instructions == "" {
		instructions = cfg.DefaultInstructions
	}
	concurrency := cfg.Concurrency
	if req.Concurrency > 0 {
		concurrency = ClampConcurrency(req.Concurrency)
	}
	timeoutSeconds := cfg.TimeoutSeconds
	if req.TimeoutSeconds > 0 {
		timeoutSeconds = ClampTimeout(req.TimeoutSeconds)
	}
	proxyURL := strings.TrimSpace(req.ProxyURL)
	if proxyURL == "" {
		proxyURL = cfg.ProxyURL
	}

	_, allCreds, _, err := a.collectCodexAccounts()
	if err != nil {
		return ProbeRun{}, fmt.Errorf("读取 CPA Codex 凭证失败: %w", err)
	}
	if len(allCreds) == 0 {
		return ProbeRun{}, fmt.Errorf("当前 CPA 凭证库中没有 Codex 凭证")
	}

	selected := selectCredentials(allCreds, req.AuthIndexes, req.IncludeCooling, req.IncludeDisabled)
	if len(selected) == 0 {
		return ProbeRun{}, fmt.Errorf("没有符合筛选条件的 Codex 凭证（可尝试勾选「包含冷却中账号」或手动勾选目标账号）")
	}

	a.runMu.Lock()
	if a.activeRun != nil && a.activeRun.Status == "running" {
		a.runMu.Unlock()
		return ProbeRun{}, fmt.Errorf("当前已有群发测试正在执行，请等待完成或先点击停止")
	}

	run := &ProbeRun{
		ID:              "run-" + time.Now().UTC().Format("20060102-150405") + "-" + randomHex(3),
		Status:          "running",
		CreatedAt:       time.Now().UTC(),
		Model:           model,
		ReasoningEffort: effort,
		Prompt:          prompt,
		Instructions:    instructions,
		ServiceTier:     strings.TrimSpace(req.ServiceTier),
		Concurrency:     concurrency,
		TimeoutSeconds:  timeoutSeconds,
		ProxyURL:        proxyURL,
		Total:           len(selected),
		Results:         make([]ProbeAccountResult, len(selected)),
	}
	for i, c := range selected {
		run.Results[i] = ProbeAccountResult{
			AuthIndex: c.AuthIndex,
			ID:        c.ID,
			Name:      c.Name,
			Email:     c.Email,
			PlanType:  c.PlanType,
			AccountID: c.AccountID,
			Health:    string(c.Health),
			Status:    "queued",
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.activeRun = run
	a.activeCancel = cancel
	snapshot := cloneRun(*run)
	a.activeWG.Add(1)
	a.runMu.Unlock()

	a.emitHostLog("info", fmt.Sprintf("开始群发探测 run=%s model=%s effort=%s accounts=%d concurrency=%d",
		run.ID, model, displayEffort(effort), len(selected), concurrency), nil)

	go a.executeRunTargets(ctx, run, selected, makeIndexSlice(len(selected)), cfg)
	return snapshot, nil
}

func (a *App) RetryProbeRun(runID string, authIndexes []string) (ProbeRun, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return ProbeRun{}, fmt.Errorf("缺少 run_id")
	}

	a.runMu.Lock()
	if a.activeRun != nil && a.activeRun.Status == "running" {
		a.runMu.Unlock()
		return ProbeRun{}, fmt.Errorf("当前已有测试正在执行，请等待完成或先点击停止")
	}
	a.runMu.Unlock()

	baseRun, found := a.store.GetRun(runID)
	if !found {
		if cur := a.ActiveRunSnapshot(); cur != nil && cur.ID == runID {
			baseRun = *cur
			found = true
		}
	}
	if !found {
		return ProbeRun{}, fmt.Errorf("未找到测试记录 %s", runID)
	}

	_, allCreds, _, err := a.collectCodexAccounts()
	if err != nil {
		return ProbeRun{}, fmt.Errorf("读取 CPA Codex 凭证失败: %w", err)
	}
	credByAuth := make(map[string]CodexCredential, len(allCreds))
	for _, c := range allCreds {
		credByAuth[c.AuthIndex] = c
	}

	wantSet := make(map[string]struct{}, len(authIndexes))
	for _, idx := range authIndexes {
		if t := strings.TrimSpace(idx); t != "" {
			wantSet[t] = struct{}{}
		}
	}

	targetIndices := make([]int, 0)
	targetCreds := make([]CodexCredential, 0)
	for i := range baseRun.Results {
		r := baseRun.Results[i]
		if len(wantSet) > 0 {
			if _, ok := wantSet[r.AuthIndex]; !ok {
				continue
			}
		} else {
			if r.Status != "failed" && r.Status != "cancelled" {
				continue
			}
		}
		cred, ok := credByAuth[r.AuthIndex]
		if !ok {
			cred = CodexCredential{
				AuthIndex: r.AuthIndex,
				ID:        r.ID,
				Name:      r.Name,
				Email:     r.Email,
				PlanType:  r.PlanType,
				AccountID: r.AccountID,
			}
		}
		targetIndices = append(targetIndices, i)
		targetCreds = append(targetCreds, cred)
	}
	if len(targetIndices) == 0 {
		return ProbeRun{}, fmt.Errorf("没有需要重试的目标账号")
	}

	cfg := a.effectiveConfig()
	a.runMu.Lock()
	if a.activeRun != nil && a.activeRun.Status == "running" {
		a.runMu.Unlock()
		return ProbeRun{}, fmt.Errorf("当前已有测试正在执行")
	}
	run := cloneRun(baseRun)
	run.Status = "running"
	run.FinishedAt = time.Time{}
	for k, slot := range targetIndices {
		c := targetCreds[k]
		run.Results[slot] = ProbeAccountResult{
			AuthIndex: c.AuthIndex,
			ID:        c.ID,
			Name:      c.Name,
			Email:     c.Email,
			PlanType:  c.PlanType,
			AccountID: c.AccountID,
			Health:    string(c.Health),
			Status:    "queued",
		}
	}
	recomputeRunCounters(&run)

	ctx, cancel := context.WithCancel(context.Background())
	a.activeRun = &run
	a.activeCancel = cancel
	snapshot := cloneRun(run)
	a.activeWG.Add(1)
	a.runMu.Unlock()

	go a.executeRunTargets(ctx, &run, targetCreds, targetIndices, cfg)
	return snapshot, nil
}

func (a *App) CancelActiveRun() bool {
	a.runMu.Lock()
	cancel := a.activeCancel
	running := a.activeRun != nil && a.activeRun.Status == "running"
	a.runMu.Unlock()
	if running && cancel != nil {
		cancel()
		return true
	}
	return false
}

func (a *App) executeRunTargets(ctx context.Context, run *ProbeRun, creds []CodexCredential, slots []int, cfg Config) {
	defer a.activeWG.Done()

	sem := make(chan struct{}, ClampConcurrency(run.Concurrency))
	var wg sync.WaitGroup

	for k, cred := range creds {
		slot := slots[k]
		wg.Add(1)
		go func(slot int, cred CodexCredential) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				a.runMu.Lock()
				run.Results[slot].Status = "cancelled"
				run.Results[slot].Error = "任务已取消"
				run.Results[slot].FinishedAt = time.Now().UTC()
				recomputeRunCounters(run)
				a.runMu.Unlock()
				return
			}

			a.runMu.Lock()
			run.Results[slot].Status = "running"
			run.Results[slot].StartedAt = time.Now().UTC()
			a.runMu.Unlock()

			reqCtx, cancel := context.WithTimeout(ctx, time.Duration(run.TimeoutSeconds)*time.Second)
			defer cancel()

			result := a.client.ProbeAccount(
				reqCtx,
				cfg,
				cred,
				run.Model,
				run.ReasoningEffort,
				run.Instructions,
				run.Prompt,
				run.ServiceTier,
				run.ProxyURL,
				func(upd ProgressUpdate) {
					a.runMu.Lock()
					if run.Results[slot].Status != "succeeded" && run.Results[slot].Status != "failed" && run.Results[slot].Status != "cancelled" {
						if upd.Status != "" {
							run.Results[slot].Status = upd.Status
						}
						if upd.TTFTMs > 0 {
							run.Results[slot].TTFTMs = upd.TTFTMs
						}
						if upd.Reply != "" {
							run.Results[slot].Reply = upd.Reply
						}
						if upd.ReasoningSummary != "" {
							run.Results[slot].ReasoningSummary = upd.ReasoningSummary
						}
						if upd.ActualModel != "" {
							run.Results[slot].ActualModel = upd.ActualModel
						}
						if upd.ActualEffort != "" {
							run.Results[slot].ActualEffort = upd.ActualEffort
						}
						if upd.ResponseID != "" {
							run.Results[slot].ResponseID = upd.ResponseID
						}
						if upd.RequestID != "" {
							run.Results[slot].RequestID = upd.RequestID
						}
						if upd.ModelsETag != "" {
							run.Results[slot].ModelsETag = upd.ModelsETag
						}
					}
					a.runMu.Unlock()
				},
			)

			a.runMu.Lock()
			run.Results[slot] = result
			recomputeRunCounters(run)
			a.runMu.Unlock()
		}(slot, cred)
	}

	wg.Wait()

	a.runMu.Lock()
	recomputeRunCounters(run)
	if ctx.Err() != nil && run.Cancelled > 0 {
		run.Status = "cancelled"
	} else {
		run.Status = "completed"
	}
	run.FinishedAt = time.Now().UTC()
	finalCopy := cloneRun(*run)
	a.activeCancel = nil
	a.runMu.Unlock()

	if err := a.store.SaveRun(finalCopy); err != nil {
		a.emitHostLog("warn", "保存群发测试记录失败: "+err.Error(), nil)
	}
	a.emitHostLog("info", fmt.Sprintf("群发探测结束 run=%s status=%s ok=%d fail=%d cancel=%d",
		finalCopy.ID, finalCopy.Status, finalCopy.Succeeded, finalCopy.Failed, finalCopy.Cancelled), nil)
}

func (a *App) ScanUpstreamModels(authIndexes []string, proxyURL string, includeCooling bool) (ModelsScanSnapshot, error) {
	cfg := a.effectiveConfig()
	_, allCreds, _, err := a.collectCodexAccounts()
	if err != nil {
		return ModelsScanSnapshot{}, fmt.Errorf("读取 CPA Codex 凭证失败: %w", err)
	}
	selected := selectCredentials(allCreds, authIndexes, includeCooling, false)
	if len(selected) == 0 {
		return ModelsScanSnapshot{}, fmt.Errorf("没有可扫描的 Codex 凭证")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	results := make([]AccountModelsResult, len(selected))
	sem := make(chan struct{}, ClampConcurrency(cfg.Concurrency))
	var wg sync.WaitGroup
	for i, cred := range selected {
		wg.Add(1)
		go func(i int, cred CodexCredential) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = a.client.FetchAccountModels(ctx, cfg, cred, strings.TrimSpace(proxyURL))
		}(i, cred)
	}
	wg.Wait()

	snap := ModelsScanSnapshot{
		FetchedAt: time.Now().UTC(),
		Total:     len(results),
		Results:   results,
	}
	for _, r := range results {
		if r.Status == "succeeded" {
			snap.Succeeded++
		} else {
			snap.Failed++
		}
	}
	_ = a.store.SaveModelsScan(snap)
	return snap, nil
}

func selectCredentials(all []CodexCredential, authIndexes []string, includeCooling, includeDisabled bool) []CodexCredential {
	if len(authIndexes) > 0 {
		want := make(map[string]struct{}, len(authIndexes))
		for _, idx := range authIndexes {
			if t := strings.TrimSpace(idx); t != "" {
				want[t] = struct{}{}
			}
		}
		out := make([]CodexCredential, 0, len(want))
		for _, c := range all {
			if _, ok := want[c.AuthIndex]; ok {
				out = append(out, c)
			}
		}
		return out
	}

	out := make([]CodexCredential, 0, len(all))
	for _, c := range all {
		switch c.Health {
		case HealthActive:
			out = append(out, c)
		case HealthCooling:
			if includeCooling {
				out = append(out, c)
			}
		default:
			if includeDisabled {
				out = append(out, c)
			}
		}
	}
	return out
}

func recomputeRunCounters(run *ProbeRun) {
	run.Total = len(run.Results)
	run.Completed = 0
	run.Succeeded = 0
	run.Failed = 0
	run.Cancelled = 0
	for _, r := range run.Results {
		switch r.Status {
		case "succeeded":
			run.Completed++
			run.Succeeded++
		case "failed":
			run.Completed++
			run.Failed++
		case "cancelled":
			run.Completed++
			run.Cancelled++
		}
	}
}

func makeIndexSlice(n int) []int {
	out := make([]int, n)
	for i := 0; i < n; i++ {
		out[i] = i
	}
	return out
}

func displayEffort(effort string) string {
	if effort == "" {
		return "default"
	}
	return effort
}
