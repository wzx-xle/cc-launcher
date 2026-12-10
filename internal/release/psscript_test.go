package release

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot 是仓库根目录（测试跑在 internal/release/ 下）。
const repoRoot = "../.."

// skipDirs 是遍历仓库时跳过的目录。
//
// 跳过 node_modules / vendor 是必须的：第三方包自带的 .ps1 不归我们管，
// 按我们的约定去校验它们只会误报。dist / tmpprobe 是构建产物与本地草稿。
var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"tmpprobe":     true,
}

// discoverPowerShellScripts 找出仓库里所有 .ps1。
//
// **自动发现，不是手写清单** —— 手写清单会漏，而且漏了是**静默**的：
// verify-windows-daemon-detach.ps1（2026-12-10 加入）当初就漏登记，于是下面
// 那两条守卫对它**完全失效**：BOM 漏了、CRLF 漏了，一路绿灯到 Windows 实机
// 才炸（PS 5.1 按 ANSI 解码中文 → 整份脚本语法错误，阶段 1 都进不去）。
//
// 自动发现把「新增 .ps1 必须记得登记」这个**需要人记得的步骤**去掉了：
// 新增的文件自动纳入守卫。
//
// 为什么这些脚本需要"字节级"的约定（而不是"能用就行"）：
//
//   - **UTF-8 BOM**：Windows PowerShell 5.1（Windows 默认的 powershell.exe）
//     读**无 BOM** 的 .ps1 时按 Windows-1252 解码 → 脚本里的中文注释变成
//     乱码 → 可能被解析成语法错误（引号/括号被误判）。PS 7 默认按 UTF-8 无 BOM
//     读，所以在 PS 7 上测**测不出来** —— 这就是 2026-10-21 用户在 Windows 上
//     实机撞到、而 CI 一直是绿的根因。
//   - **CRLF 行尾**：.gitattributes 声明 `*.ps1 text eol=crlf`（Windows 标准）。
//
// 代价是：**任何在 Linux 上用普通工具编辑 .ps1 的动作都可能悄悄破坏它**
// （Python 的通用换行转换会把 CRLF 变成 LF；不显式处理的话 BOM 也会丢）。
// 下面那两条测试就是那个守卫。
func discoverPowerShellScripts(t *testing.T) []string {
	t.Helper()

	var found []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".ps1") {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历仓库找 .ps1 失败: %v", err)
	}
	return found
}

// TestPowerShellScriptDiscoveryFindsFiles 守住"发现逻辑本身没坏"。
//
// 没有这条，自动发现一旦因为路径写错 / 目录改名而匹配不到任何文件，
// 下面那两条守卫就会**静默变成空转**（一个文件都不检查 → 全绿）。
// 恒绿比误报红危险得多 —— 那正是 2026-12-10 那次 BOM 漏掉、守卫失效的
// 同一个失败模式，只是换了个入口。
func TestPowerShellScriptDiscoveryFindsFiles(t *testing.T) {
	scripts := discoverPowerShellScripts(t)
	if len(scripts) == 0 {
		t.Fatal("没发现任何 .ps1 —— 守卫会变成空转（恒绿），发现逻辑坏了")
	}
	// 至少要有一个落在 bin/ 下：证明遍历的根目录找对了（防 repoRoot 写错）。
	hasBin := false
	for _, p := range scripts {
		if strings.Contains(filepath.ToSlash(p), "/bin/") {
			hasBin = true
			break
		}
	}
	if !hasBin {
		t.Errorf("发现的 .ps1 里没有一个在 bin/ 下（共 %d 个：%v）—— 遍历根目录可能写错了",
			len(scripts), scripts)
	}
}

// TestPowerShellScriptsHaveUTF8BOM 守住 BOM。
func TestPowerShellScriptsHaveUTF8BOM(t *testing.T) {
	bom := []byte{0xEF, 0xBB, 0xBF}
	for _, p := range discoverPowerShellScripts(t) {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", p, err)
		}
		if !bytes.HasPrefix(raw, bom) {
			t.Errorf("%s 缺 UTF-8 BOM —— Windows PowerShell 5.1 会按 Windows-1252 "+
				"解码，中文注释乱码 → 语法错误（PS 7 上测不出来，只能靠这条测试守）", p)
		}
	}
}

// TestPowerShellScriptsUseCRLF 守住行尾。
func TestPowerShellScriptsUseCRLF(t *testing.T) {
	for _, p := range discoverPowerShellScripts(t) {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", p, err)
		}
		crlf := bytes.Count(raw, []byte("\r\n"))
		lf := bytes.Count(raw, []byte("\n")) - crlf
		if lf != 0 {
			t.Errorf("%s 有 %d 处裸 LF（.gitattributes 声明 *.ps1 eol=crlf）", p, lf)
		}
		if crlf == 0 {
			t.Errorf("%s 完全没有 CRLF 行尾", p)
		}
	}
}
