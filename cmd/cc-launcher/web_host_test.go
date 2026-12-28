package main

import (
	"net"
	"strings"
	"testing"
)

// TestIsVirtualBridge 断言容器 / 虚拟网桥的接口名被判 true，物理网卡与 VPN
// 隧道被判 false。
//
// 这张表是"自动发现的 URL 条条能开"这件事的唯一守卫 —— 漏判一个 docker 网桥
// 就会多打一条在别的机器上不通的链接。
func TestIsVirtualBridge(t *testing.T) {
	bridges := []string{
		"docker0",
		"docker-br-abc",
		"br-1e7ae0147615",
		"br0",
		"br1",
		"veth80d35ab",
		"cni0",
		"flannel.1",
		"virbr0",
		"vmnet8",
		"vboxnet0",
		"bridge0",
		"vEthernet (WSL)",
		"vEthernet (Default Switch)",
	}
	for _, name := range bridges {
		if !isVirtualBridge(name) {
			t.Errorf("isVirtualBridge(%q) = false, want true（容器/虚拟网桥应被跳过）", name)
		}
	}

	real := []string{
		"enp0s31f6",
		"wlp3s0",
		"eth0",
		"Ethernet 2",
		"Wi-Fi",
		"wg0",  // WireGuard —— 在 VPN 里真的可达，必须保留
		"tun0", // 隧道
		"tap0",
		"utun3",      // macOS VPN
		"tailscale0", // Tailscale
		"zt0",        // ZeroTier
		"brcm-wlan",  // 以 br 开头但不是 bridge
		"local area connection",
	}
	for _, name := range real {
		if isVirtualBridge(name) {
			t.Errorf("isVirtualBridge(%q) = true, want false（真实网卡/隧道应保留）", name)
		}
	}
}

// TestValidateHost 断言 --host 只收纯主机名 / IPv4。
func TestValidateHost(t *testing.T) {
	ok := []string{
		"ccl.example.com",
		"192.168.1.5",
		"my_host.lan",
		"localhost",
		"dash-1.internal",
	}
	for _, v := range ok {
		if err := validateHost(v); err != nil {
			t.Errorf("validateHost(%q) = %v, want nil", v, err)
		}
	}

	bad := map[string]string{
		"":                       "空串",
		"https://x":              "带 scheme",
		"http://x":               "带 scheme",
		"x:4318":                 "带端口",
		"::1":                    "IPv6 字面量（URL 里要带方括号，与纯主机名冲突）",
		"a/b":                    "带路径",
		"a b":                    "带空格",
		"a@b":                    "带 userinfo",
		"x?y":                    "带查询串",
		"a\x00b":                 "带控制字符",
		strings.Repeat("a", 254): "超长",
	}
	for v, why := range bad {
		if err := validateHost(v); err == nil {
			t.Errorf("validateHost(%q) = nil, want error（%s）", v, why)
		}
	}
}

// TestHostListSet 断言 --host 可重复收集（Set 只收集，校验在 validateHosts）。
func TestHostListSet(t *testing.T) {
	var h hostList
	for _, v := range []string{"a.example.com", "b.example.com"} {
		if err := h.Set(v); err != nil {
			t.Fatalf("Set(%q) 返回错误: %v", v, err)
		}
	}
	if len(h.hosts) != 2 || h.hosts[0] != "a.example.com" || h.hosts[1] != "b.example.com" {
		t.Errorf("hosts = %v, want [a.example.com b.example.com]", h.hosts)
	}
	if got := h.String(); got != "a.example.com,b.example.com" {
		t.Errorf("String() = %q, want %q", got, "a.example.com,b.example.com")
	}
}

// TestValidateHosts 断言 --host 的格式校验与条数上限。
func TestValidateHosts(t *testing.T) {
	if err := validateHosts(nil); err != nil {
		t.Errorf("validateHosts(nil) = %v, want nil", err)
	}
	if err := validateHosts([]string{"a.example.com", "192.168.1.5"}); err != nil {
		t.Errorf("validateHosts(合法值) = %v, want nil", err)
	}
	// 格式非法 → 报错
	if err := validateHosts([]string{"a.example.com", "https://x"}); err == nil {
		t.Error("validateHosts(含 scheme) 应报错")
	}
	// 条数超顶 → 报错
	many := make([]string, maxExtraHosts+1)
	for i := range many {
		many[i] = "h.example.com"
	}
	if err := validateHosts(many); err == nil {
		t.Errorf("超过 %d 条时应报错", maxExtraHosts)
	}
}

// TestPrintWebURLsPrintsPlainTokenLine 断言 ccl web 的输出里有一行**纯 token**：
// 用户从终端复制 token 粘贴到 401 页面的输入框时，不必从 URL 里手工挑出 token。
func TestPrintWebURLsPrintsPlainTokenLine(t *testing.T) {
	urls := dashboardURLs("TOK", []string{"10.0.0.1"}, nil)
	out := captureStdout(t, func() { printWebURLs(urls, "TOK") })

	found := false
	for _, line := range strings.Split(out, "\n") {
		/* 整行严格等于 token：不能带缩进/标签（复制整行要能直接粘贴） */
		if line == "TOK" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("输出里应有一行只含 token 值，got:\n%s", out)
	}
}

// TestDashboardURLsCap 断言自动发现的 URL 上限 5 条（含 loopback）。
func TestDashboardURLsCap(t *testing.T) {
	ips := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5", "10.0.0.6"}
	urls := dashboardURLs("TOK", ips, nil)
	if len(urls) != maxAutoURLs {
		t.Fatalf("URL 条数 = %d, want %d（4 条真实网卡 + loopback）", len(urls), maxAutoURLs)
	}
	if urls[len(urls)-1].url != "http://127.0.0.1:4318/ui?token=TOK" {
		t.Errorf("最后一条 = %q, want loopback", urls[len(urls)-1].url)
	}
	for i := 0; i < 4; i++ {
		want := "http://10.0.0." + string(rune('1'+i)) + ":4318/ui?token=TOK"
		if urls[i].url != want {
			t.Errorf("第 %d 条 = %q, want %q", i, urls[i].url, want)
		}
	}
}

// TestDashboardURLsLoopbackAlwaysKept 断言网卡多到超过上限时 loopback 仍在。
func TestDashboardURLsLoopbackAlwaysKept(t *testing.T) {
	ips := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5"}
	urls := dashboardURLs("TOK", ips, nil)
	found := false
	for _, u := range urls {
		if strings.Contains(u.url, "127.0.0.1") {
			found = true
		}
	}
	if !found {
		t.Errorf("网卡超过上限时 loopback 被挤掉了: %v", urls)
	}
	if len(urls) != maxAutoURLs {
		t.Errorf("URL 条数 = %d, want %d", len(urls), maxAutoURLs)
	}
}

// TestDashboardURLsExtraNotCapped 断言 --host 追加的链接**不受 5 条上限限制**。
func TestDashboardURLsExtraNotCapped(t *testing.T) {
	ips := []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.4", "10.0.0.5"}
	urls := dashboardURLs("TOK", ips, []string{"a.example.com", "b.example.com"})
	if len(urls) != maxAutoURLs+2 {
		t.Fatalf("URL 条数 = %d, want %d（5 条自动 + 2 条 --host）", len(urls), maxAutoURLs+2)
	}
	last := urls[len(urls)-1]
	if !last.extra {
		t.Errorf("--host 追加的链接应标 extra=true")
	}
	if last.url != "http://b.example.com:4318/ui?token=TOK" {
		t.Errorf("最后一条 = %q, want b.example.com", last.url)
	}
}

// TestDashboardURLsDedup 断言重复的 host 只出现一次。
func TestDashboardURLsDedup(t *testing.T) {
	// --host 指向 loopback（自动部分已有）
	urls := dashboardURLs("TOK", []string{"10.0.0.1"}, []string{"127.0.0.1"})
	loopback := 0
	for _, u := range urls {
		if strings.Contains(u.url, "127.0.0.1") {
			loopback++
		}
	}
	if loopback != 1 {
		t.Errorf("loopback 出现 %d 次, want 1: %v", loopback, urls)
	}

	// --host 与真实网卡地址重复
	urls = dashboardURLs("TOK", []string{"10.0.0.1"}, []string{"10.0.0.1", "x.example.com"})
	n := 0
	for _, u := range urls {
		if strings.Contains(u.url, "10.0.0.1") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("10.0.0.1 出现 %d 次, want 1: %v", n, urls)
	}
}

// TestOpenTarget 断言 --open 打开 --host 的第一条；没给则 loopback。
func TestOpenTarget(t *testing.T) {
	if got := openTarget("TOK", []string{"a.example.com", "b.example.com"}); got != "http://a.example.com:4318/ui?token=TOK" {
		t.Errorf("openTarget(有 --host) = %q, want a.example.com 那条", got)
	}
	if got := openTarget("TOK", nil); got != "http://127.0.0.1:4318/ui?token=TOK" {
		t.Errorf("openTarget(无 --host) = %q, want loopback", got)
	}
}

// TestRunWebRejectsBadHost 断言 --host 值非法时命令报错退出，且**不打印任何
// 看板 URL**。
//
// 为什么要有这条端到端断言：validateHost / validateHosts 的单测只证明"校验函数
// 本身对"，不证明"runWeb 真的调了它"—— 变异测试把 runWeb 里那句
// validateHosts 去掉时，纯单测**全绿**（守门人漏了）。这条断言才是那个洞的
// 守门人。
func TestRunWebRejectsBadHost(t *testing.T) {
	var err error
	out := captureStdout(t, func() {
		err = runWeb([]string{"--host", "https://x.example.com"})
	})
	if err == nil {
		t.Fatal("runWeb(--host 带 scheme) 应返回错误")
	}
	if !strings.Contains(err.Error(), "https://x.example.com") {
		t.Errorf("错误信息应点名 offending value, got: %v", err)
	}
	if strings.Contains(out, "4318") || strings.Contains(out, "http://") {
		t.Errorf("校验失败时不该打印任何看板 URL, got:\n%s", out)
	}
}

// TestRunWebRejectsTooManyHosts 断言 --host 条数超顶时命令报错退出。
func TestRunWebRejectsTooManyHosts(t *testing.T) {
	args := make([]string, 0, maxExtraHosts+1)
	for i := 0; i <= maxExtraHosts; i++ {
		args = append(args, "--host", "h.example.com")
	}
	var err error
	out := captureStdout(t, func() {
		err = runWeb(args)
	})
	if err == nil {
		t.Fatalf("runWeb(%d 个 --host) 应返回错误", maxExtraHosts+1)
	}
	if strings.Contains(out, "4318") || strings.Contains(out, "http://") {
		t.Errorf("校验失败时不该打印任何看板 URL, got:\n%s", out)
	}
}

// TestRealIPv4s 断言真实网卡筛选：跳过 down / loopback / 虚拟网桥，保留物理与隧道。
func TestRealIPv4s(t *testing.T) {
	ifaces := []ifaceAddr{
		{name: "lo", up: true, loopback: true, v4: []net.IP{net.ParseIP("127.0.0.1")}},
		{name: "enp0s31f6", up: true, v4: []net.IP{net.ParseIP("192.168.1.20")}},
		{name: "wlp3s0", up: true, v4: []net.IP{net.ParseIP("10.40.219.203")}},
		{name: "wg0", up: true, v4: []net.IP{net.ParseIP("192.168.77.2")}},
		{name: "docker0", up: true, v4: []net.IP{net.ParseIP("172.17.0.1")}},
		{name: "br-1e7ae0147615", up: true, v4: []net.IP{net.ParseIP("172.19.0.1")}},
		{name: "virbr0", up: true, v4: []net.IP{net.ParseIP("192.168.122.1")}},
		{name: "enp0s31f6", up: false, v4: []net.IP{net.ParseIP("10.10.10.10")}}, // down 的网卡
		{name: "enp0s31f6", up: true, v4: []net.IP{net.ParseIP("192.168.1.20")}}, // 重复地址
	}
	got := realIPv4s(ifaces)
	want := []string{"192.168.1.20", "10.40.219.203", "192.168.77.2"}
	if len(got) != len(want) {
		t.Fatalf("realIPv4s = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("realIPv4s[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
