package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cc-launcher/internal/collector"
	"cc-launcher/internal/provider"
	"cc-launcher/internal/quota"
	"cc-launcher/internal/state"
)

// quotaHelp 是 `ccl quota --help` 的输出。
const quotaHelp = `用法: ccl quota [选项]

显示某个 provider 的额度（窗口限额 / 令牌额度 / 余额）。

**默认只读本机数据，一次网络都不发**——daemon（` + "`ccl serve`" + `）在跑时经它的
回环端点读，否则直读数据文件（数据由 daemon 周期刷新，默认 60 秒，写入
~/.cc-launcher/quota.json）。加 --refresh 才会联网查一次。

选项:
    --provider <名字>   要查询的 provider（缺省：环境变量 CCL_PROVIDER → state.json 的 active provider）
    --json              输出 JSON（pipeable to jq）
    --refresh           联网查一次并写回数据文件，然后照常输出（不需要 serve 在跑）
    -h, --help          显示本帮助并退出

输出契约:
    { "provider": "...", "source": "...", "stale": false, "fetched_at": 1793943914,
      "dimensions": [ { "id": "interval", "label": "5h", "kind": "window",
                        "duration_seconds": 18000, "used_percentage": 59,
                        "resets_at": 1793961914 } ] }

    kind 有三种：
      window  有周期 + 有分母（5h / 7d 窗口）——可画条形图
      quota   无周期 + 有分母（令牌总额度）
      balance 无分母（只有余额）——只显示数字

退出码:
    0  读到额度
    1  没有额度记录（serve 没跑 / 还没刷新过 / provider 不存在）
    2  该 provider 没有额度接口（正常状态，不是错误）

示例:
    ccl quota --provider minimax-m3 --json | jq '.dimensions[]'
    ccl quota --refresh --json          # 手动刷一次（serve 被停掉时的逃生舱）`

// quotaFlags 是 quota 子命令的 flag 集合。
type quotaFlags struct {
	provider *string
	asJSON   *bool
	refresh  *bool
}

// registerQuotaFlags 把 quota 子命令的 flag 注册到 fs，返回值供 runQuota 与
// cmd/cc-launcher/completion.go::completeAtQuota 共用。
//
// cli-shell-completion §D2：flag 改动自动同步——加新 flag 时（仅改本函数）
// completion 自动跟随。
func registerQuotaFlags(fs *flag.FlagSet) quotaFlags {
	var f quotaFlags
	f.provider = fs.String("provider", "", "要查询的 provider（缺省用 CCL_PROVIDER 环境变量，再缺省用 state.json 的 active provider）")
	f.asJSON = fs.Bool("json", false, "输出 JSON")
	f.refresh = fs.Bool("refresh", false, "联网查一次并写回数据文件（不需要 serve 在跑）")
	return f
}

// quotaExitFn 是 ccl quota 的退出钩子。
//
// 默认调 os.Exit；测试覆盖为 no-op 避免把整个 test 进程杀掉（跟 statsExitFn
// 同模式：退出码是**契约的一部分**，不能靠 return error 表达）。
var quotaExitFn = func(code int) { os.Exit(code) }

// quotaDaemonBaseURL 是 ccl quota 读额度时用的 daemon 基地址（测试可覆盖）。
var quotaDaemonBaseURL = daemonBaseURL

// quotaEndpointTimeout 是读 daemon 额度端点的超时。
//
// **500ms**：回环请求是毫秒级，500ms 足够宽松；又不至于在 daemon 假死时把
// 命令卡住（状态栏约每 300ms 调一次 → 卡住就是 abort 风暴）。
const quotaEndpointTimeout = 500 * time.Millisecond

// quotaFetchOutcome 是"走 daemon 端点"的结果。
type quotaFetchOutcome int

const (
	// quotaFetchFallback：端点不可用（连不上 / 超时 / 响应不是端点给的）
	// → **回落直读本地数据文件**。
	quotaFetchFallback quotaFetchOutcome = iota
	// quotaFetchGot：拿到了额度文档。
	quotaFetchGot
	// quotaFetchNoRecord：端点说没有额度记录（404）→ 退出码 1。
	quotaFetchNoRecord
	// quotaFetchNoInterface：端点说该 provider 没有额度接口（422）→ 退出码 2。
	quotaFetchNoInterface
)

// fetchQuotaFromDaemon 向 daemon 的只读额度端点要额度。
//
// **为什么优先走它**：daemon 在跑时，命令与状态栏拿到的是**同一份数据、同一
// 时刻的 stale 判定**；而且状态栏走的就是这条通道（零进程，几 ms）。
//
// **回落**：端点不可达 / 超时 / 响应不是端点给的 → 直读本地数据文件（同一个
// 文件、同一份组装逻辑 → 输出逐字节一致）。**回落是常态而非异常**——daemon
// 可能压根没跑（`ccl quota --refresh` 逃生舱的场景）。
func fetchQuotaFromDaemon(baseURL, providerName string) (quota.Output, quotaFetchOutcome) {
	url := fmt.Sprintf("%s%s?provider=%s", baseURL, collector.QuotaPath, neturl.QueryEscape(providerName))
	client := &http.Client{Timeout: quotaEndpointTimeout}
	resp, err := client.Get(url)
	if err != nil {
		return quota.Output{}, quotaFetchFallback
	}
	defer resp.Body.Close()

	// **只认带端点标记头的响应**：daemon 可能是**旧版本**的进程（ccl 升级了
	// 但 daemon 还在跑）→ 那时没有这个路径，mux 会回 404 "404 page not
	// found"。把它当成"没有额度记录"会让状态栏显示成空的——必须回落直读
	// 本地文件（那里有数据）。
	if resp.Header.Get(collector.QuotaEndpointHeader) != collector.QuotaEndpointHeaderValue {
		return quota.Output{}, quotaFetchFallback
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var out quota.Output
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			return quota.Output{}, quotaFetchFallback
		}
		return out, quotaFetchGot
	case http.StatusNotFound:
		return quota.Output{}, quotaFetchNoRecord
	case http.StatusUnprocessableEntity:
		return quota.Output{}, quotaFetchNoInterface
	default:
		return quota.Output{}, quotaFetchFallback
	}
}

// runQuota 是 `ccl quota` 的入口。
//
// **默认只读本机数据**：状态栏命令实测生成过程中约每 300ms 被调一次，读取侧
// **一次向外网的请求都不能发**（否则会落进 Claude Code 的 300ms 去抖窗口 +
// abort 风暴，更会打扰厂商的额度接口）。
//
// 读的是**同一个本地数据文件**——daemon 在跑时经它的回环端点读（与状态栏
// 同源同构），否则直读文件。两条路径共用同一份组装逻辑（quota.BuildOutput）
// → 输出逐字节一致。
func runQuota(args []string) error {
	fs := flag.NewFlagSet("quota", flag.ContinueOnError)
	// 自己处理 help 与错误文案：flag package 默认会把 "Usage of quota:" 打到
	// stderr 并返回 flag.ErrHelp —— 那样 `ccl quota --help` 会以 exit 1 收场。
	fs.SetOutput(io.Discard)
	fl := registerQuotaFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Println(quotaHelp)
			return nil
		}
		return err
	}

	baseDir := cclLauncherBaseDir()
	providersDir := filepath.Join(baseDir, "providers")
	st := quota.NewStore(baseDir)

	// provider 三级回落：显式 --provider > 环境变量 CCL_PROVIDER > state.json
	// 的 active provider。
	//
	// 状态栏子进程继承得到 CCL_PROVIDER，所以消费方只要传
	// `--provider "$CCL_PROVIDER"` 就行；不传也能靠环境变量兜住。
	name := strings.TrimSpace(*fl.provider)
	if name == "" {
		name = strings.TrimSpace(os.Getenv(provider.EnvProviderName))
	}
	if name == "" {
		name = strings.TrimSpace(state.NewManager(baseDir).GetActiveProvider())
	}
	if name == "" {
		fmt.Fprintln(os.Stderr, "没有指定 provider：用 --provider，或设置 CCL_PROVIDER 环境变量，或先跑一次 ccl")
		quotaExitFn(1)
		return nil
	}

	// 离线判定"该 provider 有没有额度接口"。
	ref, hasQuota, err := quota.LoadProviderRef(providersDir, name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "提供商 %q 不存在\n", name)
			quotaExitFn(1)
			return nil
		}
		fmt.Fprintf(os.Stderr, "读提供商 %q 的配置失败: %v\n", name, err)
		quotaExitFn(1)
		return nil
	}
	if !hasQuota {
		// **纯离线可判**：读 provider 配置就知道它没有额度接口。
		// 退出码 2（正常状态，不是错误）——消费方据此回落到 Claude Code 自己的
		// rate_limits。
		//
		// **说清原因**：认得出厂商但拿不到必需凭证时（方舟缺 access key），
		// 名字必须出现在消息里 —— 否则用户只看到"没有额度接口"，不知道该配什么。
		if reason := ref.NoQuotaReason(); reason != "" {
			fmt.Fprintf(os.Stderr, "提供商 %q 没有额度接口：%s\n", name, reason)
		} else {
			fmt.Fprintf(os.Stderr, "提供商 %q 没有额度接口\n", name)
		}
		quotaExitFn(2)
		return nil
	}

	var (
		dims      []quota.Dimension
		source    string
		fetchedAt int64
		// lastError 是最近一次刷新失败的原因（成功刷新后为空）。
		lastError string
	)

	// **优先走 daemon 端点**：daemon 在跑时，命令与状态栏拿到的是**同一份
	// 数据、同一时刻的 stale 判定**（状态栏走的就是这条通道）。
	//
	// `--refresh` 不走它：那条路径自己联网查 → 写文件 → 直接组装（刚查到的
	// 数据，不绕 daemon）。
	//
	// 端点不可达 / 超时 / 响应不是端点给的 → **回落直读本地文件**（同一个
	// 文件、同一份组装逻辑 → 输出逐字节一致）。
	if !*fl.refresh {
		out, outcome := fetchQuotaFromDaemon(quotaDaemonBaseURL(), name)
		switch outcome {
		case quotaFetchGot:
			return printQuotaResult(out, quota.IntervalOf(ref), *fl.asJSON)
		case quotaFetchNoRecord:
			// **失败原因一并报出来**：用户看到的不该只是"还没有记录"——
			// 真正的原因（限流 / 厂商报错）就在数据文件里躺着。
			fmt.Fprintf(os.Stderr, "还没有 %q 的额度记录%s（跑 `ccl serve` 或 `ccl quota --refresh` 抓一次）\n",
				name, failureSuffix(st, name))
			quotaExitFn(1)
			return nil
		case quotaFetchNoInterface:
			fmt.Fprintf(os.Stderr, "提供商 %q 没有额度接口\n", name)
			quotaExitFn(2)
			return nil
		}
		// quotaFetchFallback → 继续走下面的本地文件路径。
	}

	if *fl.refresh {
		// 联网查一次 → 写回数据文件 → 照常输出（输出的是**刚查到的值**）。
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fetched, err := quota.RefreshOne(ctx, ref, st)
		if err != nil {
			if errors.Is(err, quota.ErrNoQuotaInterface) {
				fmt.Fprintf(os.Stderr, "提供商 %q 没有额度接口\n", name)
				quotaExitFn(2)
				return nil
			}
			// **退避中**：被厂商限流后要等一会儿。手动刷不能冲掉退避——它打的
			// 是同一个接口。提示还剩多少秒，给用户可行动的信息。
			var bo *quota.BackoffError
			if errors.As(err, &bo) {
				wait := bo.RetryAfter - time.Now().Unix()
				if wait < 0 {
					wait = 0
				}
				fmt.Fprintf(os.Stderr,
					"提供商 %q 正在退避中（厂商限流），%d 秒后可再试\n", name, wait)
				quotaExitFn(1)
				return nil
			}
			// **失败时不写文件**（旧条目保留）→ 退出码 1。
			fmt.Fprintf(os.Stderr, "刷新 %q 的额度失败: %v\n", name, err)
			quotaExitFn(1)
			return nil
		}
		dims = fetched
		// 注意：ref.Config 可能是 nil（provider 没配 quota 块，靠 base_url
		// 自动识别）——不能直接解引用。
		if ref.Config != nil {
			source = ref.Config.Source
		}
		if source == "" {
			source = detectSource(ref)
		}
		fetchedAt = time.Now().Unix()
	} else {
		// **纯本地读**：不发起任何网络请求。
		file, err := st.Load()
		if err != nil {
			fmt.Fprintf(os.Stderr, "读额度数据失败: %v\n", err)
			quotaExitFn(1)
			return nil
		}
		entry, ok := file.EntryFor(name)
		if !ok {
			fmt.Fprintf(os.Stderr, "还没有 %q 的额度记录%s（跑 `ccl serve` 或 `ccl quota --refresh` 抓一次）\n",
				name, failureSuffix(st, name))
			quotaExitFn(1)
			return nil
		}
		dims = entry.Dimensions
		source = entry.Source
		fetchedAt = entry.FetchedAt
		lastError = entry.LastError
	}

	// 组装对外文档（stale 判定在这里，命令与 daemon 端点共用同一份实现）。
	out, ok := quota.BuildOutput(ref, quota.Entry{
		Source:     source,
		Dimensions: dims,
		FetchedAt:  fetchedAt,
		LastError:  lastError,
	}, time.Now())
	if !ok {
		fmt.Fprintf(os.Stderr, "还没有 %q 的额度记录%s（跑 `ccl serve` 或 `ccl quota --refresh` 抓一次）\n",
			name, failureSuffix(st, name))
		quotaExitFn(1)
		return nil
	}

	return printQuotaResult(out, quota.IntervalOf(ref), *fl.asJSON)
}

// failureSuffix 取出该 provider 最近一次刷新失败的原因，拼成消息的后缀。
//
// **为什么要在"还没有记录"这种消息里带上它**：那条消息原本只说"没数据"，
// 而用户真正想知道的是"为什么没数据"（限流 / 厂商报错 / 认证失败）——
// 原因就在数据文件的条目里，不说出来等于没有。
//
// 没有失败原因时返回空串（消息照旧）。
func failureSuffix(st *quota.Store, name string) string {
	file, err := st.Load()
	if err != nil {
		return ""
	}
	entry, ok := file.EntryFor(name)
	if !ok || entry.LastError == "" {
		return ""
	}
	return "：" + entry.LastError
}

// printQuotaResult 打印额度文档（JSON 或人看的表格）。
func printQuotaResult(out quota.Output, interval time.Duration, asJSON bool) error {
	if asJSON {
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	printQuotaTable(out, interval)
	return nil
}

// detectSource 猜一下 provider 用的是哪个 adapter（仅用于 --refresh 的输出
// 字段；猜不到就留空）。
func detectSource(ref quota.ProviderRef) string {
	ad, _, err := ref.Resolve()
	if err != nil {
		return ""
	}
	return ad.Name()
}

// printQuotaTable 打印给人看的额度表格。
//
// **绝对量与百分比都列**：窗口型看百分比，余额型只能看绝对量（无分母）。
func printQuotaTable(out quota.Output, interval time.Duration) {
	fmt.Printf("provider: %s\n", out.Provider)
	if out.Source != "" {
		fmt.Printf("来源: %s\n", out.Source)
	}
	fmt.Printf("抓取时间: %s", time.Unix(out.FetchedAt, 0).Format("2006-01-02 15:04:05"))
	if out.Stale {
		fmt.Printf("（已过期：超过 %s 未刷新）", interval)
	}
	fmt.Println()

	if len(out.Dimensions) == 0 {
		fmt.Println("（没有额度维度）")
		return
	}
	for _, d := range out.Dimensions {
		fmt.Printf("  %-8s %-8s", d.Label, d.Kind)
		if pct := d.UsedPct(); pct != nil {
			fmt.Printf(" 已用 %.2f%%", *pct)
		}
		if d.Used != nil {
			fmt.Printf(" 已用 %s", formatAmount(d.Used, d.Unit))
		}
		if d.Remaining != nil {
			fmt.Printf(" 剩余 %s", formatAmount(d.Remaining, d.Unit))
		}
		if d.Limit != nil && d.Used == nil {
			fmt.Printf(" 总量 %s", formatAmount(d.Limit, d.Unit))
		}
		if d.Unlimited {
			fmt.Print(" 无限")
		}
		if d.ResetsAt != nil {
			fmt.Printf(" 重置 %s", d.ResetsAt.Format("2006-01-02 15:04"))
		}
		if d.ExpiresAt != nil {
			fmt.Printf(" 到期 %s", d.ExpiresAt.Format("2006-01-02 15:04"))
		}
		fmt.Println()
	}
}

// formatAmount 格式化绝对量（带单位）。
func formatAmount(v *float64, unit string) string {
	if v == nil {
		return ""
	}
	s := fmt.Sprintf("%.4f", *v)
	// 去掉多余的尾随零（%.4f 会把 400.0000 变成 "400.0000"）。
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if unit != "" && unit != "%" {
		s += " " + unit
	}
	return s
}
