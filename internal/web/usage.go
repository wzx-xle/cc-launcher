package web

import (
	"errors"
	"net/http"
	"time"

	"cc-launcher/internal/stats"
)

// usageSource 是用量数据的来源标记。
//
// **纯 ASCII**：这个值会出现在 JSON 文档里，给消费方一个不依赖猜测的判据。
const usageSource = "local-telemetry"

// usageResponse 是 GET /api/providers/{name}/usage 的响应。
//
// **数据来自本机遥测**（Claude Code 上报的 OTel metrics，落 ~/.cc-launcher/telemetry.db），
// **不是**厂商侧的用量接口 —— source 字段明说这一点，消费方不该拿它当账单
// （厂商侧还包含别的客户端、别的账号，以及各家不同的缓存折扣）。
type usageResponse struct {
	Provider string       `json:"provider"`
	Source   string       `json:"source"`
	Dates    usageDates   `json:"dates"`
	Windows  usageWindows `json:"windows"`
}

// usageDates 是三个窗口的日历日期。
//
// **由服务端算**（时区 = 服务器本地时区）：消费方不必自己算"今天几号"，
// 跨时区访问时也不会与服务端错开一天。
type usageDates struct {
	Today     string `json:"today"`
	Yesterday string `json:"yesterday"`
	WeekStart string `json:"week_start"`
}

// usageWindows 是三个窗口的用量。
//
// **固定字段而不是 map**：键集是确定的（前端直接取，不用查表），也便于断言
// "不多不少就这三个窗口"。
type usageWindows struct {
	Today     usageWindow `json:"today"`
	Yesterday usageWindow `json:"yesterday"`
	Week      usageWindow `json:"week"`
}

// usageWindow 是一个窗口的词元用量。
type usageWindow struct {
	// Total 是四类词元之和（输入 + 输出 + 缓存读 + 缓存写）。
	//
	// **四类都算**：缓存写虽然几乎恒为 0，但它确实有值（讯飞链路 90 天里有
	// 2 天非零）—— 少算一类，总量就跟真实消耗对不上。
	Total         int64 `json:"total"`
	Input         int64 `json:"input"`
	Output        int64 `json:"output"`
	CacheRead     int64 `json:"cache_read"`
	CacheCreation int64 `json:"cache_creation"`
	// CacheRatio 是缓存词元占总词元的比例（0~1）。
	//
	// **nil 表示总量为零、比例无定义** —— 不是 0。0 说的是"测到了、值正好
	// 是 0"，nil 说的是"这一格没有数据"。界面据此显示占位符而不是 0%。
	CacheRatio *float64 `json:"cache_ratio"`
}

// usageInterval 是一个窗口的半开区间 [Since, Until)。
type usageInterval struct {
	Since time.Time
	Until time.Time
}

// usageIntervals 是三个窗口的区间。
type usageIntervals struct {
	Today     usageInterval
	Yesterday usageInterval
	Week      usageInterval
}

// resolveUsageIntervals 按给定时刻的时区算出三段窗口的区间。
//
// **上界取"明日 00:00"而不是 now**：与 resolveWindow 的既有语义一致 ——
// until=now 会把 captured_at 略晚于请求时刻的行（时钟漂移、未来的 metric）
// 悄悄剔掉。
//
// **窗口过滤按 metric 的消费时刻**（m.captured_at），不是 session 的开始时刻
// —— 这是 internal/stats 的既有语义：跨零点的会话，昨天的会话今天仍在消耗，
// 那部分算**今天**的用量。
func resolveUsageIntervals(now time.Time) usageIntervals {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	tomorrow := today.AddDate(0, 0, 1)

	// 本周一：Weekday() 的 Monday=1、Sunday=0 —— 直接减 (weekday-1) 天在
	// 星期日会算成"往后一天"（0-1 = -1），所以先绕回 1~7 的表示。
	offset := (7 + int(today.Weekday()) - 1) % 7
	weekStart := today.AddDate(0, 0, -offset)

	return usageIntervals{
		Today:     usageInterval{Since: today, Until: tomorrow},
		Yesterday: usageInterval{Since: today.AddDate(0, 0, -1), Until: today},
		Week:      usageInterval{Since: weekStart, Until: tomorrow},
	}
}

// usageWindowOf 聚合一个窗口的词元用量。
//
// **零网络**：只读本地遥测库（usage-cache-ratio change 的口径也在这里共用：
// TotalTokens / CacheRatio 都来自 internal/stats）。
func usageWindowOf(dbPath string, providerName string, iv usageInterval) (usageWindow, error) {
	res, err := stats.QueryStats(dbPath, stats.Query{
		Provider: providerName,
		Since:    iv.Since,
		Until:    iv.Until,
	})
	if err != nil {
		// **遥测库不存在不是错误**：用户从没跑过 Claude Code 时就是这个状态，
		// 报"三段都是 0"比报"没有数据库"对用户更有用（界面显示"还没有用量
		// 记录"）。真的读不出数据才报 500。
		if errors.Is(err, stats.ErrNoDatabase) {
			return usageWindow{}, nil
		}
		return usageWindow{}, err
	}
	t := res.Totals
	return usageWindow{
		Total:         t.TotalTokens(),
		Input:         t.InputTokens,
		Output:        t.OutputTokens,
		CacheRead:     t.CacheRead,
		CacheCreation: t.CacheCreate,
		CacheRatio:    stats.RatioPtr(t.CacheRatio()),
	}, nil
}

// handleAPIProviderUsage 处理 GET /api/providers/{name}/usage：读某个 provider
// 的今天 / 昨日 / 本周用量。
//
// **零网络**：只读本地遥测库，与 /api/stats 同一性质（前端会频繁调用它）。
func (s *Server) handleAPIProviderUsage(w http.ResponseWriter, r *http.Request) {
	pm := s.opts.Providers
	if pm == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "provider 管理不可用")
		return
	}
	name := r.PathValue("name")
	// 名字先过白名单：下面要把它拼进 SQL 的 provider 过滤条件，不校验就等于
	// 让任意字符串进查询（且可能命中别的 provider）。
	if !validProviderName(name) {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}
	// provider 存在性用 Manager.Exists —— **不查额度**：用量与额度无关，
	// 不该被"这个 provider 有没有额度接口"影响。
	if !pm.Exists(name) {
		writeJSONError(w, http.StatusNotFound, "provider 不存在")
		return
	}

	now := s.now()
	ivs := resolveUsageIntervals(now)

	today, err := usageWindowOf(s.opts.DBPath, name, ivs.Today)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	yesterday, err := usageWindowOf(s.opts.DBPath, name, ivs.Yesterday)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	week, err := usageWindowOf(s.opts.DBPath, name, ivs.Week)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, usageResponse{
		Provider: name,
		Source:   usageSource,
		Dates: usageDates{
			Today:     ivs.Today.Since.Format("2006-01-02"),
			Yesterday: ivs.Yesterday.Since.Format("2006-01-02"),
			WeekStart: ivs.Week.Since.Format("2006-01-02"),
		},
		Windows: usageWindows{
			Today:     today,
			Yesterday: yesterday,
			Week:      week,
		},
	})
}
