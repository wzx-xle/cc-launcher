package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenServeLog_WritesToStateDirectory 断言：serve 的日志落在**启动器的
// 状态目录**里（不是靠启动方重定向 stdout 决定）。
//
// daemon-lifecycle 里有这条 requirement："ccl serve records its log to a local
// file" —— 且要求写在状态目录、仅用户可读、不无界增长。
//
// **本机实测的由来**：手动启动的 daemon 把日志写到了 /tmp/ccl-daemon.log
// （启动脚本重定向的），而 /tmp 里的东西迟早被清 → 出问题想看日志时已经没了。
func TestOpenServeLog_WritesToStateDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	f, err := openServeLog()
	if err != nil {
		t.Fatalf("打开 serve 日志失败: %v", err)
	}
	defer f.Close()

	path := filepath.Join(home, ".cc-launcher", "serve.log")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("日志文件应落在状态目录: %v", err)
	}
}

// TestOpenServeLog_Appends 断言：再次打开是**追加**，不是覆盖 —— daemon 重启
// 不能把上一轮的日志抹掉。
func TestOpenServeLog_Appends(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	f1, err := openServeLog()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f1.WriteString("第一轮\n"); err != nil {
		t.Fatal(err)
	}
	f1.Close()

	f2, err := openServeLog()
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	if _, err := f2.WriteString("第二轮\n"); err != nil {
		t.Fatal(err)
	}
	f2.Close()

	data, err := os.ReadFile(filepath.Join(home, ".cc-launcher", "serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "第一轮") || !strings.Contains(string(data), "第二轮") {
		t.Errorf("日志应是追加的，实际内容: %q", string(data))
	}
}

// TestOpenServeLog_UserOnly 断言：日志**仅用户可读**（可能含本机路径信息）。
func TestOpenServeLog_UserOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	f, err := openServeLog()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	info, err := os.Stat(filepath.Join(home, ".cc-launcher", "serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("权限 = %o, want 600", perm)
	}
}

// TestOpenServeLog_TruncatesWhenTooBig 断言：超过上限时**截断**（不无界增长）。
func TestOpenServeLog_TruncatesWhenTooBig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".cc-launcher")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "serve.log")
	// 造一个超过上限的文件
	big := make([]byte, serveLogMaxSize+1024)
	for i := range big {
		big[i] = 'x'
	}
	if err := os.WriteFile(path, big, 0600); err != nil {
		t.Fatal(err)
	}

	f, err := openServeLog()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("截断后\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > serveLogMaxSize {
		t.Errorf("截断后仍超上限: %d", info.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "截断后") {
		t.Error("截断后新写的日志应还在")
	}
}
