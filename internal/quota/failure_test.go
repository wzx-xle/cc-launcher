package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newapiOKBody 是 New API adapter 认得的成功响应。
const newapiOKBody = `{"code":true,"data":{"total_granted":1,"total_used":0,"total_available":1}}`

// TestOutput_FieldNamesAreBidirectional 断言：对外文档的**字段名清单是双向契约**
// —— 多一个字段、少一个字段都红。
//
// **为什么不能只断言"该有的有"**：会话接口那次就是因为单向包含断言，
// 实现多报了一个字段而没人发现（spec 的清单与实现脱节）。这里断言**键集
// 恰好相等**。
//
// last_error 是 omitempty → 两个场景各自的精确键集。
func TestOutput_FieldNamesAreBidirectional(t *testing.T) {
	ref := ProviderRef{Name: "p1", Config: &Config{Source: "newapi"}}
	now := time.Now()

	t.Run("没有失败原因", func(t *testing.T) {
		out, ok := BuildOutput(ref, Entry{
			Source:     "newapi",
			FetchedAt:  now.Unix(),
			Dimensions: []Dimension{{ID: "x", Kind: "window"}},
		}, now)
		if !ok {
			t.Fatal("应有输出")
		}
		assertJSONKeys(t, out, []string{
			"provider", "source", "stale", "fetched_at", "dimensions",
		})
	})

	t.Run("有失败原因", func(t *testing.T) {
		out, ok := BuildOutput(ref, Entry{
			Source:     "newapi",
			FetchedAt:  now.Unix(),
			Dimensions: []Dimension{{ID: "x", Kind: "window"}},
			LastError:  "厂商限流",
		}, now)
		if !ok {
			t.Fatal("应有输出")
		}
		assertJSONKeys(t, out, []string{
			"provider", "source", "stale", "fetched_at", "dimensions", "last_error",
		})
	})
}

// assertJSONKeys 断言对象的 JSON 键集**恰好等于**给定清单（多一个少一个都红）。
func assertJSONKeys(t *testing.T, v any, want []string) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for k := range m {
		got[k] = true
	}
	for _, k := range want {
		if !got[k] {
			t.Errorf("输出缺少字段 %q（实际键集: %v）", k, keysOf(m))
		}
		delete(got, k)
	}
	for k := range got {
		t.Errorf("输出多了字段 %q（清单: %v）——字段名清单是双向契约，多报也算破坏", k, want)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// expireEntry 把某条目的抓取时间改旧、下次刷新时刻清零 —— 让它在**下一轮**
// 立刻到期（否则刷新周期没到，池压根不会去查，测不到失败落盘那条路）。
func expireEntry(t *testing.T, st *Store, name string) {
	t.Helper()
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := f.EntryFor(name)
	if !ok {
		t.Fatalf("%s 应有条目", name)
	}
	e.FetchedAt = time.Now().Add(-time.Hour).Unix()
	e.NextAt = 0
	// **EntryFor 返回的是值拷贝** —— 必须写回 map，否则改的是副本。
	f.Entries[name] = e
	if err := st.Save(f); err != nil {
		t.Fatal(err)
	}
}

// TestRefreshAll_RecordsFailureReason 断言：刷新失败时，**失败原因落进条目**
// —— 旧额度数据保留，原因是新信息。
//
// 原因原本只在 daemon 日志里 → 用户只看到"额度没更新"，不知道是限流还是厂商
// 报错。日志会被清、也可能根本找不到。
func TestRefreshAll_RecordsFailureReason(t *testing.T) {
	var fail atomic.Bool
	fail.Store(false) // 第 1 轮成功
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"code":false,"message":"厂商炸了"}`)
			return
		}
		fmt.Fprint(w, newapiOKBody)
	}))
	defer srv.Close()

	refs := []ProviderRef{{
		Name:   "p1",
		Config: &Config{Source: "newapi", Endpoint: srv.URL},
		APIKey: "sk-1",
	}}
	st := NewStore(t.TempDir())

	// 第 1 轮：成功 → 有额度数据
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := f.EntryFor("p1")
	if !ok {
		t.Fatal("应有条目")
	}
	if e.FetchedAt <= 0 {
		t.Fatal("成功刷新后应有抓取时间")
	}
	if e.LastError != "" {
		t.Errorf("成功刷新后不该有失败原因: %q", e.LastError)
	}

	// 第 2 轮：失败 → 旧数据保留 + 原因记上
	fail.Store(true)
	expireEntry(t, st, "p1")
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err = st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, ok = f.EntryFor("p1")
	if !ok {
		t.Fatal("失败后条目应保留（既有 requirement）")
	}
	if e.LastError == "" {
		t.Error("失败后条目里应记下失败原因")
	}
	if e.FetchedAt <= 0 {
		t.Error("失败后旧的抓取时间应保留")
	}
	if len(e.Dimensions) == 0 {
		t.Error("失败后旧的额度数据应保留")
	}

	// 第 3 轮：又成功 → 原因清掉
	fail.Store(false)
	expireEntry(t, st, "p1")
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err = st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, _ = f.EntryFor("p1")
	if e.LastError != "" {
		t.Errorf("成功刷新后失败原因应被清掉: %q", e.LastError)
	}
}

// TestRefreshAll_FailureReasonWithoutQuotaData 断言：**从没成功过**的 provider
// 失败后也有原因可看 —— 条目会被补建，但里面**没有额度数据**。
//
// 这类 provider（厂商从第一天就报错）原先连条目都没有 → 失败原因无处可落 →
// 界面上只剩一句"还没有额度记录"，用户不知道厂商在报什么。
func TestRefreshAll_FailureReasonWithoutQuotaData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"code":false,"message":"厂商炸了"}`)
	}))
	defer srv.Close()

	refs := []ProviderRef{{
		Name:   "p1",
		Config: &Config{Source: "newapi", Endpoint: srv.URL},
		APIKey: "sk-1",
	}}
	st := NewStore(t.TempDir())
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := f.EntryFor("p1")
	if !ok {
		t.Fatal("失败后应补建条目（否则失败原因无处可落）")
	}
	if e.LastError == "" {
		t.Error("条目里应记下失败原因")
	}
	if e.FetchedAt > 0 {
		t.Error("从没成功过 → 不该有抓取时间")
	}
	if len(e.Dimensions) > 0 {
		t.Errorf("从没成功过 → 不该有维度数据: %+v", e.Dimensions)
	}
}

// TestRefreshAll_FailureReasonHasNoSecretMaterial 断言：失败原因里**不含
// 密钥材料**（厂商可能把请求内容回显出来）。
func TestRefreshAll_FailureReasonHasNoSecretMaterial(t *testing.T) {
	const secret = "sk-SUPERSECRETKEY"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"code":false,"message":"token %s 无效"}`, secret)
	}))
	defer srv.Close()

	refs := []ProviderRef{{
		Name:   "p1",
		Config: &Config{Source: "newapi", Endpoint: srv.URL},
		APIKey: secret,
	}}
	st := NewStore(t.TempDir())
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := f.EntryFor("p1")
	if !ok {
		t.Fatal("应有条目")
	}
	if e.LastError == "" {
		t.Fatal("应记下失败原因")
	}
	if contains(e.LastError, secret) {
		t.Errorf("失败原因里不该出现密钥材料: %q", e.LastError)
	}
}

// TestRefreshAll_FailureReasonIsTruncated 断言：失败原因有长度上限（厂商可能
// 回显整个响应体，不截断会让数据文件膨胀）。
func TestRefreshAll_FailureReasonIsTruncated(t *testing.T) {
	long := ""
	for i := 0; i < 2000; i++ {
		long += "错误详情"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(w, `{"code":false,"message":%q}`, long)
	}))
	defer srv.Close()

	refs := []ProviderRef{{
		Name:   "p1",
		Config: &Config{Source: "newapi", Endpoint: srv.URL},
		APIKey: "sk-1",
	}}
	st := NewStore(t.TempDir())
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := f.EntryFor("p1")
	if r := []rune(e.LastError); len(r) > maxFailureReasonRunes+1 {
		t.Errorf("失败原因应被截断，实际 %d 个字符", len(r))
	}
}

// TestRefreshAll_FailureReasonIsSingleLine 断言：失败原因压成一行（多行报错
// 塞进 JSON 字段不好读）。
func TestRefreshAll_FailureReasonIsSingleLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "第一行\n第二行\r\n第三行")
	}))
	defer srv.Close()

	refs := []ProviderRef{{
		Name:   "p1",
		Config: &Config{Source: "newapi", Endpoint: srv.URL},
		APIKey: "sk-1",
	}}
	st := NewStore(t.TempDir())
	if err := RefreshAll(context.Background(), refs, nil, st, nil, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	f, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := f.EntryFor("p1")
	if contains(e.LastError, "\n") || contains(e.LastError, "\r") {
		t.Errorf("失败原因应压成一行: %q", e.LastError)
	}
}

// contains 是 strings.Contains 的薄封装（让断言读起来更短）。
func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
