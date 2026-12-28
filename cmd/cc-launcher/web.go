package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"cc-launcher/internal/sessiondir"
	"cc-launcher/internal/web"
)

// dashPort 是看板（daemon）的端口，必须与 daemon 的监听端口一致。
const dashPort = 4318

const (
	// maxAutoURLs 是**自动发现**的看板 URL 条数上限（含 loopback）。
	//
	// loopback 单独占一格且永不丢失 —— 它是"同一台机器上打开看板"唯一稳的
	// 入口；真实网卡最多 maxAutoURLs-1 条，超出按接口顺序截断。
	maxAutoURLs = 5

	// maxExtraHosts 是 --host 追加条数的硬顶。--host 不受 maxAutoURLs 限制
	// （用户显式点名，每个都是他要的入口），但要有个顶防手滑传一百次。
	maxExtraHosts = 20
)

// webHelp 是 `ccl web --help` 的输出。
const webHelp = `用法: ccl web [--rotate | --open] [--host <主机名>]...

打印控制台的访问 URL（含 token）。控制台由 OTel daemon 在 :4318 上提供，
不新增端口、不新增进程。

控制台有三个视图：
  用量      token / cost 的统计看板（原看板页，行为不变）
  提供商    在线编辑 provider 配置、查看与按需刷新额度
  Claude    在线编辑用户级的 ~/.claude/settings.json 与 ~/.claude/CLAUDE.md

选项:
    --rotate      轮换访问 token（旧的 URL 与已签发的 session 立即失效）
    --open        用系统默认浏览器打开看板
    --host <名>   额外打印一条用该主机名的 URL（可重复；不受自动发现的条数上限限制）
    -h, --help    显示本帮助并退出

说明：
  - URL 形如 http://<主机>:4318/ui?token=<tok>；首次访问会种一个
    HttpOnly session cookie 并重定向到不带 token 的 /ui。
  - 输出另含一行纯 token（单独一行、只有 token 值）：控制台 401 页面
    要求输入 token（如 session 过期）时直接复制这一行粘贴即可。
  - 自动发现的 URL：每块真实网卡一条（跳过 Docker / 虚拟机 / WSL 的虚拟网桥，
    它们在别的机器上不通），外加 127.0.0.1，最多 5 条。
  - --host 只收主机名或 IPv4（不含端口 / scheme / 路径）；域名能不能用要自己
    保证（DNS 要解析到本机、4318 端口要可达）—— ccl 不做连通性检查。
  - token 存在 ~/.cc-launcher/web-token（权限 0600）。
  - **拿到 token 就能改本机配置**：provider 配置里有明文凭证，CLAUDE.md 决定
    Claude Code 的行为。token 泄漏了就跑 "ccl web --rotate"（旧的 URL 与
    已签发的 session 立即失效）。
  - daemon 监听 :4318 是全网卡的，同一局域网里拿到 token 的人同样能改配置。
    用 --host 指定公网域名 = 把 token 暴露到公网，慎用。
  - 直接用 claude 启动的会话没有 provider / 项目维度（显示"未知"）；
    通过 ccl 启动的会话才有。
  - 历史 session 的 cwd 回填是 daemon 的数据维护动作，在 ccl serve --backfill。`

// hostList 是可重复的 `--host` flag 的载体（实现 flag.Value）。
//
// 为什么不用 fs.String：标准库没有"可重复 flag"，fs.String 传两次后者覆盖前者。
// 为什么不用 flag.Func：它没有 String()，读不回已收集的值 —— 打印与 --open
// 选目标都要读同一份，两个来源迟早分叉。
type hostList struct {
	hosts []string
}

// String 实现 flag.Value。
func (h *hostList) String() string {
	return strings.Join(h.hosts, ",")
}

// Set 实现 flag.Value：只收集，不校验。
//
// 校验统一放在 runWeb 里的 validateHosts —— 那样错误信息是我们自己的中文，
// 而不是 stdlib 那句 "invalid value ... for flag -host:" 里再套一层英文
// （值还会在两处各出现一次）。
func (h *hostList) Set(v string) error {
	h.hosts = append(h.hosts, v)
	return nil
}

// validateHosts 校验 --host 收集到的所有值：格式 + 条数上限。
//
// 在拼 URL 之前跑：校验不过就退出 —— 不打半截 URL、不拉起 daemon。
func validateHosts(hosts []string) error {
	if len(hosts) > maxExtraHosts {
		return fmt.Errorf("--host 最多 %d 条（收到 %d 条）", maxExtraHosts, len(hosts))
	}
	for _, v := range hosts {
		if err := validateHost(v); err != nil {
			return err
		}
	}
	return nil
}

// validateHost 校验 --host 的值：只接受纯主机名或 IPv4。
//
// 为什么这么严：一条 --host 永远表示"一个主机名"，端口恒为 4318 —— 用户不需要
// 记"什么时候会加端口、什么时候不加"。带 scheme / 端口 / 路径的值直接报错，
// 而不是静默纠正（静默纠正 = 用户以为自己连的是 HTTPS，实际是明文 HTTP）。
//
// 字符集外的 ':' 顺带把 IPv6 字面量（::1）也拒了：URL 里它要写成
// http://[::1]:4318/...，与"纯主机名"的语义冲突，且本机 IPv6 只有链路本地
// 地址（需带 zone id），跨网段不可达。
func validateHost(v string) error {
	if v == "" {
		return errors.New("--host 的值不能为空")
	}
	if len(v) > 253 {
		return fmt.Errorf("--host 的值 %q 太长（%d 字符，上限 253）", v, len(v))
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_':
		default:
			return fmt.Errorf("--host 的值 %q 不合法：只接受主机名或 IPv4（不含端口 / scheme / 路径）", v)
		}
	}
	return nil
}

// registerWebFlags 把 web 子命令的 flag 注册到 fs，返回值供 runWeb 与
// cmd/cc-launcher/completion.go::completeAtWeb 共用。
//
// cli-shell-completion §D2：flag 改动自动同步——加新 flag 时（仅改本函数）
// completion 自动跟随。
func registerWebFlags(fs *flag.FlagSet) (rotate, open *bool, hosts *hostList) {
	rotate = fs.Bool("rotate", false, "轮换访问 token（旧的 URL 与 session 立即失效）")
	open = fs.Bool("open", false, "用系统默认浏览器打开看板")
	hosts = &hostList{}
	fs.Var(hosts, "host", "额外打印一条用该主机名的 URL（可重复）")
	return
}

// runWeb 是 `ccl web` 的入口。
//
// 行为（web-usage-stats-ui §D9 / spec §"ccl web is the entry point to the
// dashboard"）：
//   - 默认：确保 daemon 在跑（不在则 fork），打印带 token 的看板 URL
//   - --rotate：轮换 token，并提示旧 URL / 旧 session 失效
//   - --open：用系统浏览器打开看板 URL
//   - --host：额外追加用指定主机名的 URL（可重复，不受自动发现的条数上限限制）
//
// 语义边界（web-backfill-to-serve §D2）：本子命令的 flag **全部是关于看板
// 本身**的（打印入口 / 吊销入口 / 打开入口）。daemon 数据维护类动作
// （历史 cwd 回填）在 `ccl serve --backfill`。
//
// 关键约束：**打印 URL 与轮换 token 都不要求 daemon 在跑**。
func runWeb(args []string) error {
	fs := flag.NewFlagSet("web", flag.ContinueOnError)
	// 自己处理 help：flag package 默认会打 "Usage of web:" 并返回 ErrHelp，
	// 那样 `ccl web --help` 会以 exit 1 收场。
	fs.SetOutput(io.Discard)
	rotate, open, hosts := registerWebFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Println(webHelp)
			return nil
		}
		return err
	}

	// --host 的值在**拼 URL 之前**校验：不过就退出，不打半截 URL、不拉 daemon。
	if err := validateHosts(hosts.hosts); err != nil {
		return err
	}

	baseDir := cclLauncherBaseDir()
	tokenPath := filepath.Join(baseDir, web.TokenFileName)

	// --rotate：重新生成 token 并覆盖。旧 token 与由它派生的全部 session
	// cookie 立即失效（cookie 的 HMAC key 就是 token；daemon 每次请求都
	// 重新读 token 文件 → 无需重启 daemon）。
	if *rotate {
		tok, err := web.RotateToken(tokenPath)
		if err != nil {
			return fmt.Errorf("轮换 token 失败: %w", err)
		}
		fmt.Println("✓ token 已轮换")
		fmt.Println("  旧的看板 URL 与此前签发的 session cookie 已全部失效，需要用下面的新 URL 重新访问。")
		printWebURLs(dashboardURLs(tok, lanIPv4s(), hosts.hosts), tok)
		return nil
	}

	// token：不存在则生成（daemon 启动时也会做同样的事，两边读同一个文件）。
	tok, err := web.LoadOrCreateToken(tokenPath)
	if err != nil {
		return fmt.Errorf("准备访问 token 失败: %w", err)
	}

	// 确保 daemon 在跑（看板随 daemon 生死——design §D1 的代价由这一步消化）。
	if started, err := ensureDaemonRunning(); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ OTel daemon 未就绪: %v（看板可能打不开，URL 先给你）\n", err)
	} else if started {
		fmt.Println("✓ OTel daemon 已拉起（监听 :4318）")
	}

	printWebURLs(dashboardURLs(tok, lanIPv4s(), hosts.hosts), tok)

	if *open {
		if err := openBrowser(openTarget(tok, hosts.hosts)); err != nil {
			return fmt.Errorf("打开浏览器失败: %w", err)
		}
	}
	return nil
}

// dashURL 是一条要打印的看板 URL；extra 标记它是否由 --host 指定。
type dashURL struct {
	url   string
	extra bool
}

// dashboardURLs 组装要打印的看板 URL（顺序即打印顺序）。
//
// 自动部分：真实网卡地址（截断到 maxAutoURLs-1 条）+ 127.0.0.1。
// 额外部分：--host 指定的全部（**不受上限约束**，与自动部分重复的跳过）。
//
// 拆成纯函数是为了能直接断言返回值 —— "上限 5 条"、"追加不受限"、"去重"这
// 三条规则若只能靠捕获 stdout 来测，就得连网卡列表一起注入。
func dashboardURLs(tok string, realIPs []string, extraHosts []string) []dashURL {
	var out []dashURL
	seen := map[string]bool{}

	add := func(host string, extra bool) bool {
		if host == "" || seen[host] {
			return false
		}
		seen[host] = true
		out = append(out, dashURL{
			url:   fmt.Sprintf("http://%s:%d/ui?token=%s", host, dashPort, tok),
			extra: extra,
		})
		return true
	}

	real := 0
	for _, ip := range realIPs {
		if real >= maxAutoURLs-1 {
			break
		}
		if add(ip, false) {
			real++
		}
	}
	add("127.0.0.1", false)
	for _, h := range extraHosts {
		add(h, true)
	}
	return out
}

// openTarget 决定 --open 打开哪条 URL：--host 的第一条；没给 --host 则 127.0.0.1。
//
// 为什么不是"自动发现的第一条"：那是有线 / 无线 / 隧道里按接口顺序的第一个，
// 用户当前未必连着它所在的网络。127.0.0.1 是唯一保证能开的。
func openTarget(tok string, extraHosts []string) string {
	if len(extraHosts) > 0 {
		return fmt.Sprintf("http://%s:%d/ui?token=%s", extraHosts[0], dashPort, tok)
	}
	return fmt.Sprintf("http://127.0.0.1:%d/ui?token=%s", dashPort, tok)
}

// printWebURLs 打印组装好的看板 URL，外加一行**纯 token**。
//
// --host 追加的那几条在行尾标注出来 —— 用户要能一眼分出哪些是自动发现的、
// 哪些是自己点的（自动发现的只在这台机器的网卡上可达）。
//
// 纯 token 行（行内只有 token 值，不带标签）是给"控制台 401 页面要求输入
// token"准备的：用户从终端复制这一行就能直接粘贴，不必从 URL 里挑 token。
func printWebURLs(urls []dashURL, token string) {
	fmt.Println()
	fmt.Println("用量看板：")
	for _, u := range urls {
		if u.extra {
			fmt.Printf("  %s   (--host 指定)\n", u.url)
		} else {
			fmt.Printf("  %s\n", u.url)
		}
	}
	fmt.Println()
	fmt.Println("访问 token（页面要求输入时粘贴）：")
	/* 顶格、行内只有 token 值：三击选整行复制不会带上前导空白 */
	fmt.Println(token)
	fmt.Println()
	fmt.Println("  首次访问会把 token 换成 session cookie 并重定向到不带 token 的地址。")
}

// newCwdResolver 构造 Claude Code 会话目录的 cwd 反查器。
func newCwdResolver() (*sessiondir.Resolver, error) {
	dir, err := sessiondir.DefaultProjectsDir()
	if err != nil {
		return nil, err
	}
	return sessiondir.NewResolver(dir), nil
}

// ifaceAddr 是 net.Interface 的可测试替身：只保留枚举地址用得到的字段。
type ifaceAddr struct {
	name     string
	up       bool
	loopback bool
	v4       []net.IP
}

// collectIfaces 读系统网卡，产出 ifaceAddr 列表（读失败返回空 → 没有自动地址）。
//
// 只读网卡地址，**不发任何网络包**（纯本地枚举）。
func collectIfaces() []ifaceAddr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]ifaceAddr, 0, len(ifaces))
	for _, iface := range ifaces {
		a := ifaceAddr{
			name:     iface.Name,
			up:       iface.Flags&net.FlagUp != 0,
			loopback: iface.Flags&net.FlagLoopback != 0,
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				a.v4 = append(a.v4, v4)
			}
		}
		out = append(out, a)
	}
	return out
}

// realIPv4s 从网卡列表里挑出"真实网卡"的 IPv4 地址（保持网卡顺序）。
//
// 跳过容器 / 虚拟网桥（isVirtualBridge）：那些地址在别的机器上不通
// （docker0 的 172.17.0.1 是容器内部网关），打出来只是噪音。
func realIPv4s(ifaces []ifaceAddr) []string {
	var out []string
	seen := map[string]bool{}
	for _, iface := range ifaces {
		if !iface.up || iface.loopback {
			continue
		}
		if isVirtualBridge(iface.name) {
			continue
		}
		for _, ip := range iface.v4 {
			s := ip.String()
			if seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// lanIPv4s 返回本机所有"真实网卡"的 IPv4 地址。
func lanIPv4s() []string {
	return realIPv4s(collectIfaces())
}

// virtualBridgePrefixes 是"容器 / 虚拟网桥"接口名的前缀匹配表（小写化后比对）。
//
// 为什么靠接口名而不是路由表："这个地址别人能不能访问到"的真正判据是路由表，
// 但 Go 标准库拿不到它（/proc/net/route 是 Linux 专有，Windows 得走
// GetAdaptersAddresses 手工算前缀）—— 跨平台唯一便宜的判据就是接口名。
//
// 代价是启发式：会误判（某个真实网卡恰好叫 bridgeX）也会漏判（某种容器运行时
// 用了别的名字）。两种误判的代价一样 —— 多一行打不开的链接，不影响功能。
var virtualBridgePrefixes = []string{
	"docker",    // docker0 / docker-xxx
	"br-",       // docker 自定义网桥
	"veth",      // 容器 veth 对
	"cni",       // CNI 网桥
	"flannel",   // flannel.1
	"virbr",     // libvirt
	"vmnet",     // VMware
	"vboxnet",   // VirtualBox
	"bridge",    // macOS Docker（bridge0）
	"vethernet", // Windows Hyper-V / WSL / Docker
}

// isVirtualBridge 判断接口名是不是容器 / 虚拟网桥。
//
// **不排除** VPN 与隧道（wg / tun / tap / utun / tailscale / zt 前缀）—— 它们
// 的地址在对应的网络里是真的可达的，正是用户想访问看板的那条路。
func isVirtualBridge(name string) bool {
	n := strings.ToLower(name)
	for _, p := range virtualBridgePrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	// Linux classic bridge：br0 / br1（br + 全数字）。
	if strings.HasPrefix(n, "br") && allDigits(n[2:]) {
		return true
	}
	// Windows 的 WSL / Hyper-V 适配器名里带这些词。
	if strings.Contains(n, "wsl") || strings.Contains(n, "hyper-v") {
		return true
	}
	return false
}

// allDigits 判断字符串是否非空且全为数字。
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
