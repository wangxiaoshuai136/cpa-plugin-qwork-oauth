package cpa

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginapi"
)

func resolveOAuthDir() string {
	for _, c := range []string{"../oauth", "../../oauth", "oauth"} {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return "../oauth"
}

func (p *Plugin) panelCredential() (*credential, *credentialFile, error) {
	cfg := p.Config()
	dir := resolveOAuthDir()
	files, _ := filepath.Glob(filepath.Join(dir, "qwenwork-*.json"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc credentialFile
		if err := json.Unmarshal(raw, &doc); err != nil {
			continue
		}
		if doc.Disabled {
			continue
		}
		cred, err := credentialFromStorage(raw, cfg)
		if err == nil {
			return cred, &doc, nil
		}
	}
	cred, err := credentialFromStorage(nil, cfg)
	if err != nil {
		return nil, nil, err
	}
	return cred, &credentialFile{AuthKind: "local", AuthDir: cfg.AuthDir}, nil
}

func (p *Plugin) handleManagementRegister(raw []byte) (any, error) {
	return pluginapi.ManagementRegistrationResponse{
		Routes: []pluginapi.ManagementRoute{
			{Method: http.MethodGet, Path: "/v0/management/qwenwork/api/state", Description: "QWork account, quota and model state"},
		},
		Resources: []pluginapi.ResourceRoute{
			{Path: "/panel", Menu: "千问办公", Description: "千问办公账号与额度面板（静态页面，通过管理鉴权读取数据）"},
			{Path: "/icon.png", Description: "QWork icon"},
		},
	}, nil
}

func (p *Plugin) handleManagementHandle(raw []byte) (any, error) {
	var req pluginapi.ManagementRequest
	_ = json.Unmarshal(raw, &req)
	path := strings.ToLower(req.Path)
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if strings.HasSuffix(path, "/icon.png") {
		h := http.Header{}
		h.Set("Content-Type", "image/png")
		h.Set("Cache-Control", "no-cache")
		return pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: h, Body: iconBytes()}, nil
	}
	if strings.Contains(path, "/api/state") {
		return p.handlePanelState()
	}
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	return pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: h, Body: []byte(panelHTML)}, nil
}

type panelState struct {
	Account struct {
		Name string `json:"name"`
		ID   string `json:"id"`
		Kind string `json:"kind"`
	} `json:"account"`
	Plan         string   `json:"plan"`
	Quota        *float64 `json:"quota"`
	Monthly      *float64 `json:"monthly"`
	MonthlyShare *float64 `json:"monthlyShare"`
	Long         *float64 `json:"longterm"`
	LongShare    *float64 `json:"longtermShare"`
	Daily        *float64 `json:"daily"`
	Models       int      `json:"models"`
	Error        string   `json:"error,omitempty"`
}

func (p *Plugin) handlePanelState() (any, error) {
	var st panelState
	cred, doc, err := p.panelCredential()
	if err != nil {
		st.Error = "凭据不可用: " + err.Error()
	} else {
		if doc != nil {
			st.Account.Name = firstNonEmpty(doc.DisplayName, doc.Label, "—")
			st.Account.ID = doc.AccountID
			st.Account.Kind = doc.AuthKind
			if st.Account.Kind == "" {
				st.Account.Kind = "local"
			}
		}
		acct, wallets, e := fetchQuotaData(p, cred)
		if e != nil {
			st.Error = e.Error()
		} else {
			st.Plan = acct.Data.Plan.Name
			st.Quota = acct.Data.Quota.Remaining
			st.Monthly = wallets.Data.MonthlyCredits.TotalBalance
			st.Long = wallets.Data.LongtermCredits.TotalBalance
			st.Daily = wallets.Data.DailyCredits.TotalBalance
			authID := ""
			if doc != nil {
				authID = doc.AccountID
			}
			st.MonthlyShare, st.LongShare = walletRemaining(authID, wallets)
		}
	}
	st.Models = len(StaticModels(strings.Trim(strings.TrimSpace(p.Config().ModelPrefix), "/")))
	body, _ := json.Marshal(st)
	h := http.Header{}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	return pluginapi.ManagementResponse{StatusCode: http.StatusOK, Headers: h, Body: body}, nil
}

const panelHTML = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>QWork OAuth</title>
<style>
:root{--bg:#0b0f16;--card:#121826;--line:#243047;--text:#e8eefc;--muted:#8b96ab;--accent:#34d399}
*{box-sizing:border-box}body{margin:0;background:radial-gradient(900px 400px at 20% -10%,rgba(52,211,153,.16),transparent 60%),var(--bg);color:var(--text);font:14px/1.55 "Segoe UI","Microsoft YaHei",system-ui}
.wrap{max-width:760px;margin:0 auto;padding:26px 18px 50px}
h1{font-size:20px;margin:0 0 16px}
.cards{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin-bottom:14px}
.card{background:linear-gradient(180deg,#141b2b,#0f1420);border:1px solid var(--line);border-radius:14px;padding:14px 16px}
.label{font-size:12px;color:var(--muted)}.value{font-size:22px;font-weight:650;margin-top:4px}
.muted{color:var(--muted)}input{background:#0d121b;border:1px solid var(--line);color:var(--text);border-radius:9px;padding:8px 10px;width:100%}
button{background:#1a2335;color:var(--text);border:1px solid var(--line);border-radius:9px;padding:8px 14px;cursor:pointer}
@media(max-width:720px){.cards{grid-template-columns:1fr 1fr}}
</style></head><body><div class="wrap">
<h1>千问办公</h1>
<form id="auth" class="card" style="display:none;margin-bottom:14px">
  <label class="label" for="key">管理密钥</label>
  <div style="display:flex;gap:8px;margin-top:8px"><input id="key" type="password" placeholder="粘贴 CPA 管理密钥" required><button type="submit">确定</button></div>
  <p class="muted" style="font-size:12px">数据通过 /v0/management/qwenwork/api/state 读取，需要管理密钥。</p>
</form>
<div class="cards">
  <div class="card"><div class="label">总剩余额度</div><div class="value" id="quota">—</div></div>
  <div class="card"><div class="label">每月订阅积分</div><div class="value" id="monthly">—</div><div class="label" id="monthlyShare"></div></div>
  <div class="card"><div class="label">其他积分</div><div class="value" id="long">—</div><div class="label" id="longShare"></div></div>
  <div class="card"><div class="label">每日额度</div><div class="value" id="daily">—</div></div>
</div>
<div class="card"><div class="label">账号</div><div id="account" style="margin-top:6px">—</div><div class="muted" id="meta" style="font-size:12px"></div></div>
<div class="card" style="margin-top:14px"><div class="label">状态</div><div id="status" class="muted" style="margin-top:6px">加载中…</div></div>
</div>
<script>
const KEY_NAMES=['cli-proxy-auth','managementKey','management_key','management-key'];
const MANUAL_KEY_NAME='qwenwork.managementKey';
const authForm=document.getElementById('auth');
const keyInput=document.getElementById('key');
const statusElement=document.getElementById('status');
const numberFormat=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:2});
const balanceText=value=>Number.isFinite(value)?numberFormat.format(value):'—';
const shareText=value=>Number.isFinite(value)?('剩余约 '+numberFormat.format(value)+'%'):'';
function parseStoredKey(value){
  if(!value) return '';
  const raw=value.trim();
  let entry;
  try{entry=JSON.parse(raw);}catch(e){
    return raw.startsWith('{')||raw.startsWith('[')?'':raw;
  }
  if(typeof entry==='string') return entry.trim();
  if(entry&&typeof entry==='object'){
    for(const key of [entry.state?.managementKey,entry.managementKey,entry.management_key,entry.key,entry.token,entry.secret]){
      if(typeof key==='string'&&key.trim()) return key.trim();
    }
    return '';
  }
  return raw;
}
function readStoredKey(){
  const manualKey=sessionStorage.getItem(MANUAL_KEY_NAME);
  if(manualKey) return manualKey;
  for(const name of KEY_NAMES){
    const key=parseStoredKey(localStorage.getItem(name))||parseStoredKey(sessionStorage.getItem(name));
    if(key) return key;
  }
  return '';
}
async function load(){
  try{
    const key=readStoredKey();
    if(!key){
      authForm.style.display='block';
      statusElement.textContent='需要管理密钥';
      return;
    }
    authForm.style.display='none';
    statusElement.textContent='加载中…';
    const r=await fetch('/v0/management/qwenwork/api/state',{headers:{Authorization:'Bearer '+key}});
    if(r.status===401){
      sessionStorage.removeItem(MANUAL_KEY_NAME);
      authForm.style.display='block';
      statusElement.textContent='管理密钥无效';
      return;
    }
    if(!r.ok) throw new Error('HTTP '+r.status);
    const d=await r.json();
    document.getElementById('quota').textContent=balanceText(d.quota);
    document.getElementById('monthly').textContent=balanceText(d.monthly);
    document.getElementById('long').textContent=balanceText(d.longterm);
    document.getElementById('daily').textContent=balanceText(d.daily);
    document.getElementById('monthlyShare').textContent=shareText(d.monthlyShare);
    document.getElementById('longShare').textContent=shareText(d.longtermShare);
    document.getElementById('account').textContent=(d.account&&d.account.name)||'—';
    document.getElementById('meta').textContent='套餐 '+(d.plan||'—')+' · 认证 '+(d.account&&d.account.kind||'—')+' · '+(d.models||0)+' 个模型';
    statusElement.textContent=d.error?('错误：'+d.error):'正常';
  }catch(e){statusElement.textContent='请求失败：'+e.message;}
}
authForm.addEventListener('submit',event=>{
  event.preventDefault();
  const key=keyInput.value.trim();
  if(!key) return;
  sessionStorage.setItem(MANUAL_KEY_NAME,key);
  keyInput.value='';
  return load();
});
load();
</script></body></html>`
