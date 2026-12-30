package quota

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// arkBaseURL 是方舟 Agent Plan 的 base URL（识别方舟 adapter 靠它）。
const arkBaseURL = "https://ark.cn-beijing.volces.com/api/plan"

// TestRequiredCredentials_OnlyArkDeclares 断言：**只有**方舟声明了额外凭证。
//
// 其余 adapter 不实现 Credentialer（类型断言取不到即视为不需要额外凭证）——
// 它们查额度只需要推理 key。
func TestRequiredCredentials_OnlyArkDeclares(t *testing.T) {
	declares := map[string]bool{}
	for _, ad := range adapters {
		_, ok := ad.(Credentialer)
		declares[ad.Name()] = ok
	}
	if !declares["ark"] {
		t.Error("ark adapter 应声明必需凭证（access key + secret key）")
	}
	for _, name := range []string{"minimax", "deepseek", "newapi", "codex2api"} {
		if declares[name] {
			t.Errorf("%s adapter 不该声明额外凭证（它只需要推理 key）", name)
		}
	}
}

// TestRequiredCredentials_NamesCarryNoSecrets 断言：凭证项里**只有名称**，
// 没有任何密钥材料 —— 这一项会被写进错误消息、界面提示与日志。
func TestRequiredCredentials_NamesCarryNoSecrets(t *testing.T) {
	ad, ok := AdapterByName("ark")
	if !ok {
		t.Fatal("找不到 ark adapter")
	}
	cr, ok := ad.(Credentialer)
	if !ok {
		t.Fatal("ark adapter 应实现 Credentialer")
	}
	creds := cr.RequiredCredentials(ProviderInfo{
		AccessKey: "AKREALACCESSKEY",
		SecretKey: "SKREALSECRETKEY",
	})
	if len(creds) != 2 {
		t.Fatalf("应声明两项凭证，实际 %d 项", len(creds))
	}
	blob := ""
	for _, c := range creds {
		blob += c.Name + "\x00" + c.Description + "\x00"
		for _, e := range c.EnvVars {
			blob += e + "\x00"
		}
	}
	for _, secret := range []string{"AKREALACCESSKEY", "SKREALSECRETKEY"} {
		if strings.Contains(blob, secret) {
			t.Errorf("凭证项里不该出现密钥材料 %q", secret)
		}
	}
	if creds[0].Name != "access key" || creds[1].Name != "secret key" {
		t.Errorf("凭证名称不对: %q / %q", creds[0].Name, creds[1].Name)
	}
}

// TestResolve_MissingCredentials_NoQuotaInterface 断言：**认得出厂商但拿不到
// 必需凭证**的 provider 按"没有额度接口"处理，且说清缺哪一项。
func TestResolve_MissingCredentials_NoQuotaInterface(t *testing.T) {
	cases := []struct {
		name      string
		quota     map[string]any
		wantWords []string
	}{
		{
			name:  "quota 块里两个凭证都没有",
			quota: map[string]any{"source": "ark"},
			// 没说环境变量 → 环境变量兜底不生效（见下一个用例）
			wantWords: []string{"access key", "secret key"},
		},
		{
			name:      "只有 access key",
			quota:     map[string]any{"source": "ark", "accessKey": "AKonly"},
			wantWords: []string{"secret key"},
		},
		{
			name:      "只有 secret key",
			quota:     map[string]any{"source": "ark", "secretKey": "SKonly"},
			wantWords: []string{"access key"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// **隔离环境变量**：本用例断言的是"没有凭据"，环境里若恰好有
			// VOLCENGINE_* 会把结论变成"有凭据"。
			t.Setenv(arkAccessKeyEnv, "")
			t.Setenv(arkSecretKeyEnv, "")

			dir := t.TempDir()
			writeProvider(t, dir, "ark-x", map[string]any{
				"env": map[string]any{
					"ANTHROPIC_BASE_URL":   arkBaseURL,
					"ANTHROPIC_AUTH_TOKEN": "ark-inference-key",
				},
				"quota": tc.quota,
			})
			ref, hasQuota, err := LoadProviderRef(dir, "ark-x")
			if err != nil {
				t.Fatal(err)
			}
			if hasQuota {
				t.Fatal("拿不到必需凭证 → 应判为没有额度接口")
			}
			reason := ref.NoQuotaReason()
			if reason == "" {
				t.Fatal("应给出缺哪一项的原因")
			}
			for _, w := range tc.wantWords {
				if !strings.Contains(reason, w) {
					t.Errorf("原因 %q 里应点名 %q", reason, w)
				}
			}
			// **Resolve 与 hasQuota 必须一致**（否则 web 与命令各说各话）。
			_, _, rerr := ref.Resolve()
			if !errors.Is(rerr, ErrNoQuotaInterface) {
				t.Fatalf("Resolve 应报 ErrNoQuotaInterface，实际 %v", rerr)
			}
		})
	}
}

// TestRefFromConfig_NoQuotaBlockKeepsQuota 断言：**没有 quota 块**不等于没有
// 额度接口 —— MiniMax / DeepSeek 靠 base_url 识别，照样有额度。
//
// 一刀切"没 quota 块就不显示额度"会把它们的额度抹掉。
func TestRefFromConfig_NoQuotaBlockKeepsQuota(t *testing.T) {
	for _, tc := range []struct{ name, baseURL string }{
		{"minimax", "https://api.minimax.cn/anthropic"},
		{"deepseek", "https://api.deepseek.com/anthropic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProvider(t, dir, tc.name, map[string]any{
				"env": map[string]any{
					"ANTHROPIC_BASE_URL":   tc.baseURL,
					"ANTHROPIC_AUTH_TOKEN": "sk-key",
				},
			})
			ref, hasQuota, err := LoadProviderRef(dir, tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if !hasQuota {
				t.Fatalf("%s 没有 quota 块也该有额度接口", tc.name)
			}
			if _, _, err := ref.Resolve(); err != nil {
				t.Fatalf("Resolve 应成功，实际 %v", err)
			}
		})
	}
}

// TestRefFromConfig_NoQuotaBlockIgnoresEnvVars 断言：**没有 quota 块**时，
// 环境变量里的 AK/SK **不生效**。
//
// 进程环境里带的是"某一个账号"的凭证，而 provider 可能属于**另一个账号**
// —— 拿它去查会把那个账号的额度显示成这个 provider 的（静默串数据）。
func TestRefFromConfig_NoQuotaBlockIgnoresEnvVars(t *testing.T) {
	t.Setenv(arkAccessKeyEnv, "AKFROMENV")
	t.Setenv(arkSecretKeyEnv, "SKFROMENV")

	dir := t.TempDir()
	writeProvider(t, dir, "ark-other", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   arkBaseURL,
			"ANTHROPIC_AUTH_TOKEN": "ark-inference-key",
		},
	})
	ref, hasQuota, err := LoadProviderRef(dir, "ark-other")
	if err != nil {
		t.Fatal(err)
	}
	if hasQuota {
		t.Fatal("没有 quota 块 → 环境变量兜底不生效 → 应判为没有额度接口")
	}
	if !strings.Contains(ref.NoQuotaReason(), "access key") {
		t.Errorf("原因应点名 access key，实际 %q", ref.NoQuotaReason())
	}
}

// TestRefFromConfig_QuotaBlockRescuesFromEnv 断言：**配了 quota 块**时，
// 环境变量可以兜底（这正是 provider 配置注释里写的那条路）。
func TestRefFromConfig_QuotaBlockRescuesFromEnv(t *testing.T) {
	t.Setenv(arkAccessKeyEnv, "AKFROMENV")
	t.Setenv(arkSecretKeyEnv, "SKFROMENV")

	dir := t.TempDir()
	writeProvider(t, dir, "ark-env", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   arkBaseURL,
			"ANTHROPIC_AUTH_TOKEN": "ark-inference-key",
		},
		"quota": map[string]any{"source": "ark"},
	})
	ref, hasQuota, err := LoadProviderRef(dir, "ark-env")
	if err != nil {
		t.Fatal(err)
	}
	if !hasQuota {
		t.Fatal("配了 quota 块 + 环境变量有凭证 → 应有额度接口")
	}
	if _, _, err := ref.Resolve(); err != nil {
		t.Fatalf("Resolve 应成功，实际 %v", err)
	}
}

// TestEnumerate_SkipsProviderWithoutCredentials 断言：缺凭证的 provider
// **不进刷新池** —— 它每轮都会白查一次（且必然失败）。
func TestEnumerate_SkipsProviderWithoutCredentials(t *testing.T) {
	t.Setenv(arkAccessKeyEnv, "")
	t.Setenv(arkSecretKeyEnv, "")

	dir := t.TempDir()
	writeProvider(t, dir, "ark-no-creds", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   arkBaseURL,
			"ANTHROPIC_AUTH_TOKEN": "ark-inference-key",
		},
	})
	writeProvider(t, dir, "minimax-ok", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   "https://api.minimax.cn/anthropic",
			"ANTHROPIC_AUTH_TOKEN": "sk-key",
		},
	})
	refs, err := Enumerate(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, r := range refs {
		names[r.Name] = true
	}
	if names["ark-no-creds"] {
		t.Error("缺凭证的 provider 不该进刷新池")
	}
	if !names["minimax-ok"] {
		t.Error("minimax-ok 该被枚举")
	}
}

// TestRefreshAll_SkipsProviderWithoutCredentials 断言：缺凭证的 provider 不
// 占用额度池、不发请求（用一个会记录请求的假 server 验证它压根没被问过）。
func TestRefreshAll_SkipsProviderWithoutCredentials(t *testing.T) {
	t.Setenv(arkAccessKeyEnv, "")
	t.Setenv(arkSecretKeyEnv, "")

	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		fmt.Fprint(w, `{"Result":{"AFPSubscription":{"Quota":100,"Used":1}}}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeProvider(t, dir, "ark-no-creds", map[string]any{
		"env": map[string]any{
			"ANTHROPIC_BASE_URL":   arkBaseURL,
			"ANTHROPIC_AUTH_TOKEN": "ark-inference-key",
		},
		"quota": map[string]any{"source": "ark", "endpoint": srv.URL},
	})
	refs, err := Enumerate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 0 {
		t.Fatalf("缺凭证的 provider 不该被枚举，实际 %d 个", len(refs))
	}
	st := NewStore(t.TempDir())
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("不该发出任何额度请求，实际 %d 次", got)
	}
}

// TestCredentialHint_NoQuotaBlockDoesNotMentionEnvVars 断言：没有 quota 块时
// **不提环境变量** —— 那条路走不通（没有配置对象 → 不读环境变量）。
func TestCredentialHint_NoQuotaBlockDoesNotMentionEnvVars(t *testing.T) {
	ref := ProviderRef{Name: "ark-x"} // Config == nil → 没有 quota 块
	missing := []Credential{{
		Name:    "access key",
		EnvVars: []string{arkAccessKeyEnv},
	}}
	hint := credentialHint(ref, missing)
	if !strings.Contains(hint, "access key") {
		t.Errorf("提示应点名 access key，实际 %q", hint)
	}
	if strings.Contains(hint, arkAccessKeyEnv) {
		t.Errorf("没有 quota 块时不该提环境变量（那条路无效），实际 %q", hint)
	}
}

// TestCredentialHint_WithQuotaBlockMentionsEnvVars 断言：配了 quota 块时，
// 环境变量是**可用的**兜底 → 提示里应当给出。
func TestCredentialHint_WithQuotaBlockMentionsEnvVars(t *testing.T) {
	ref := ProviderRef{Name: "ark-x", Config: &Config{Source: "ark"}}
	missing := []Credential{{
		Name:    "access key",
		EnvVars: []string{arkAccessKeyEnv},
	}}
	hint := credentialHint(ref, missing)
	if !strings.Contains(hint, arkAccessKeyEnv) {
		t.Errorf("配了 quota 块时提示应给出环境变量名，实际 %q", hint)
	}
}

// TestCredentialHint_NoSecretMaterial 断言：提示里不出现任何密钥材料。
func TestCredentialHint_NoSecretMaterial(t *testing.T) {
	ref := ProviderRef{Name: "ark-x", Config: &Config{Source: "ark"}}
	missing := []Credential{{Name: "access key", EnvVars: []string{arkAccessKeyEnv}}}
	hint := credentialHint(ref, missing)
	for _, secret := range []string{os.Getenv(arkAccessKeyEnv), os.Getenv(arkSecretKeyEnv)} {
		if secret != "" && strings.Contains(hint, secret) {
			t.Errorf("提示里不该出现密钥材料 %q", secret)
		}
	}
}
