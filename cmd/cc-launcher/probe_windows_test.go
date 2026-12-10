//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"testing"
)

// TestConfigureSetpgidDetachesDaemon 钉住「Windows 上 daemon 必须脱离控制台」这件事。
//
// 回归了会怎样：`DETACHED_PROCESS` 被删掉 → daemon 重新继承启动它的控制台 →
//  1. shell `exit` 之后终端窗口不关（控制台要等所有附着进程退出）
//  2. 用户强关窗口 → conhost 发 `CTRL_CLOSE_EVENT` → Go 映射成 SIGTERM → daemon 被误杀
//
// 这两个症状都不报错、不崩溃，只是「东西悄悄没了」—— 没有测试盯着就极难发现，
// 所以在这里钉死。
//
// 断言 `CREATE_NEW_PROCESS_GROUP` 也在，是为了防止有人把它当成「Setpgid 的 Windows
// 对应物」只留它一个：它**只挡 Ctrl+C**，挡不住 `CTRL_CLOSE_EVENT`（后者发给所有
// 附着在控制台上的进程，不管进程组归属）—— 单用它两个症状一个都修不了。
func TestConfigureSetpgidDetachesDaemon(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	configureSetpgid(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr 为 nil —— Windows 上 daemon 会继承父进程的控制台")
	}

	flags := cmd.SysProcAttr.CreationFlags
	if flags&detachedProcess == 0 {
		t.Errorf("CreationFlags 缺 DETACHED_PROCESS（实际 %#x）—— daemon 仍会挂在终端控制台上", flags)
	}
	if flags&syscall.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Errorf("CreationFlags 缺 CREATE_NEW_PROCESS_GROUP（实际 %#x）", flags)
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("HideWindow 未设 —— 将来 daemon 若变成 GUI 进程会突然弹窗")
	}
}
