package editing

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// PhotoCraft invokes the official desktop application and its matching CLI.
// Only working files under edits are passed to the editor. Neither the PATH nor
// the UI supplies commands, flags, or the location of the executables.
type PhotoCraft struct {
	root, gui, cli string
	mu             sync.Mutex
	sessionSeen    bool // guarded by mu; a vanished session file is not a clean exit
}

func NewPhotoCraft(root string) *PhotoCraft {
	return NewPhotoCraftWithInstall(root, root)
}

// NewPhotoCraftWithInstall keeps restored projects and editor sessions separate
// while reusing only the binaries from the original installation.
func NewPhotoCraftWithInstall(root, installRoot string) *PhotoCraft {
	p := &PhotoCraft{root: filepath.Clean(root)}
	dir := os.Getenv("PHOTO_NOTES_PHOTOCRAFT_DIR")
	if dir == "" {
		dir = filepath.Join(installRoot, "editors", "photocraft")
		if runtime.GOOS == "darwin" {
			if _, err := os.Stat(filepath.Join(dir, "PhotoCraft.app")); errors.Is(err, os.ErrNotExist) {
				dir = "/Applications"
			}
		}
	}
	if filepath.IsAbs(dir) {
		p.gui, p.cli = photoCraftBins(dir, runtime.GOOS)
	}
	return p
}

func photoCraftBins(dir, platform string) (string, string) {
	switch platform {
	case "windows":
		return filepath.Join(dir, "photocraft.exe"), filepath.Join(dir, "photocraft-cli.exe")
	case "darwin":
		// The official universal bundle ships both binaries in Contents/MacOS.
		switch filepath.Base(filepath.Clean(dir)) {
		case "MacOS":
		case "PhotoCraft.app":
			dir = filepath.Join(dir, "Contents", "MacOS")
		default:
			dir = filepath.Join(dir, "PhotoCraft.app", "Contents", "MacOS")
		}
		return filepath.Join(dir, "PhotoCraft"), filepath.Join(dir, "photocraft-cli")
	default:
		return filepath.Join(dir, "photocraft"), filepath.Join(dir, "photocraft-cli")
	}
}

func (p *PhotoCraft) Available() error {
	if !filepath.IsAbs(p.root) {
		return errors.New("请为 PhotoCraft 指定本地工作目录")
	}
	for _, path := range []string{p.gui, p.cli} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
			return errors.New("未找到完整的 PhotoCraft，请检查桌面程序和命令行工具是否安装在一起")
		}
	}
	return nil
}

// Check each component, including Windows directory junctions. External
// programs take paths, so they cannot use the host application's os.Root.
func (p *PhotoCraft) workFile(path string, output bool) bool {
	dir := filepath.Join(p.root, "edits")
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(path) != path {
		return false
	}
	for cur := filepath.Dir(path); cur != p.root; cur = filepath.Dir(cur) {
		info, err := os.Lstat(cur)
		if err != nil || !info.IsDir() || filepath.Dir(cur) == cur {
			return false
		}
	}
	info, err := os.Lstat(path)
	if output {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// v0.24.6 imports preferences.json only on first launch, before config.toml
// exists. Opt out of automatic update checks without rewriting user settings.
func initialPhotoCraftPreferences(dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, "config.toml")); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "preferences.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(`{"general":{"automaticallyCheckUpdates":false}}`)
	return errors.Join(err, f.Close())
}

func (p *PhotoCraft) command(cmd *exec.Cmd) error {
	editors := filepath.Join(p.root, "editors")
	config := filepath.Join(editors, "PhotoCraftData")
	scratch := filepath.Join(p.root, "scratch")
	temp := filepath.Join(scratch, "photocraft")
	cache := filepath.Join(config, "cache")
	for _, dir := range []string{editors, config, cache, scratch, temp} {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return errors.New("无法创建 PhotoCraft 配置或暂存目录，请检查磁盘空间和写入权限")
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return errors.New("PhotoCraft 配置或暂存目录无效，不能使用链接或目录联接")
		}
	}
	if err := initialPhotoCraftPreferences(config); err != nil {
		return errors.New("无法准备 PhotoCraft 偏好设置，请检查编辑器目录的写入权限")
	}
	cmd.Dir = temp
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "PHOTOCRAFT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	// The default scratch disk "(system temp)" uses Rust's std::env::temp_dir().
	// PHOTOCRAFT_CONFIG_DIR includes logs, presets and crash recovery. A QA
	// binary override must never redirect writes into the deployment directory.
	cmd.Env = append(cmd.Env, "PHOTOCRAFT_CONFIG_DIR="+config, "XDG_CACHE_HOME="+cache,
		"TEMP="+temp, "TMP="+temp, "TMPDIR="+temp, "SQLITE_TMPDIR="+temp)
	return nil
}

// CLI warnings may contain private paths and document contents. Keep bounded
// diagnostics in memory and expose only fixed messages.
type photoCraftLog struct{ data, tail []byte }

func (l *photoCraftLog) Write(b []byte) (int, error) {
	// Startup warnings can precede the actual CLI failure by many lines.
	n := min(len(b), 16384-len(l.data))
	l.data = append(l.data, b[:n]...)
	const limit = 4096
	rest := b[n:]
	if len(rest) > limit {
		rest = rest[len(rest)-limit:]
	}
	if excess := len(l.tail) + len(rest) - limit; excess > 0 {
		l.tail = l.tail[:copy(l.tail, l.tail[excess:])]
	}
	l.tail = append(l.tail, rest...)
	return len(b), nil
}

func (l *photoCraftLog) message(failed bool) string {
	log := strings.ToLower(string(l.data))
	if failed {
		log += strings.ToLower(string(l.tail))
		switch {
		case strings.Contains(log, "no space"), strings.Contains(log, "disk full"), strings.Contains(log, "os error 112"):
			return "PhotoCraft 没有足够的磁盘空间，请检查工作目录和暂存盘"
		case strings.Contains(log, "permission denied"), strings.Contains(log, "access is denied"), strings.Contains(log, "os error 32"):
			return "PhotoCraft 无法读写工作文件，请检查权限或等工程保存完毕后重试"
		case strings.Contains(log, "invalid archive"), strings.Contains(log, "invalid zip"), strings.Contains(log, "unexpected eof"), strings.Contains(log, "invalid magic"):
			return "PhotoCraft 输入文件格式无效或内容不完整，请核对工程后重试"
		case strings.Contains(log, "memory"):
			return "PhotoCraft 可用内存不足，请关闭其他工程后重试"
		case strings.Contains(log, "unexpected argument"), strings.Contains(log, "unknown option"):
			return "PhotoCraft 命令行版本不兼容，请使用配套的桌面版和命令行工具"
		default:
			return "PhotoCraft 转换失败，请检查文件格式、工程完整性和可用空间"
		}
	}
	// JPEG compression and flattening the working layers are intentional
	// when producing a finished image. Retain any *other* warning on the
	// same invocation (for example, an ICC conversion or missing font).
	hasWarning := false
	for line := range strings.SplitSeq(log, "\n") {
		w, ok := strings.CutPrefix(strings.TrimSpace(line), "warning: ")
		if !ok || w == "lossy compression" {
			continue
		}
		const flattened = " layer(s) flattened; layers, masks and blend modes are not kept"
		if n, ok := strings.CutSuffix(w, flattened); ok && n != "" && strings.Trim(n, "0123456789") == "" {
			continue
		}
		hasWarning = true
		break
	}
	if !hasWarning {
		return ""
	}
	switch {
	case strings.Contains(log, "profile"), strings.Contains(log, "icc"):
		return "PhotoCraft 提示色彩配置可能发生变化，请核对颜色"
	case strings.Contains(log, "font"):
		return "PhotoCraft 提示字体可能发生替换，请核对文字"
	case strings.Contains(log, "bit depth"), strings.Contains(log, "8-bit"):
		return "PhotoCraft 提示输出色深有变化，请核对渐变和色调"
	default:
		return "PhotoCraft 转换时有兼容性提示，请核对成片效果"
	}
}

func (p *PhotoCraft) Convert(ctx context.Context, input, output string) (string, error) {
	if err := p.Available(); err != nil {
		return "", err
	}
	if !p.workFile(input, false) {
		return "", errors.New("PhotoCraft 输入副本缺失、为空或路径无效，请检查工程后重试")
	}
	if !p.workFile(output, true) {
		return "", errors.New("PhotoCraft 输出目录无效或目标文件已存在，未覆盖已有文件")
	}
	from, to := strings.ToLower(filepath.Ext(input)), strings.ToLower(filepath.Ext(output))
	image := func(ext string) bool { return ext == ".jpg" || ext == ".jpeg" || ext == ".png" }
	args := []string{"convert", input, output}
	switch {
	case from == ".pcraft" && image(to):
		args = append(args, "--metadata", "scrub")
		if to != ".png" {
			args = append(args, "--quality", "95")
		}
	case (image(from) || from == ".rw2") && to == ".pcraft":
	default:
		return "", errors.New("可由 JPEG、PNG 或 RW2 创建工程，成片支持 JPEG 和 PNG")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.cli, args...)
	if err := p.command(cmd); err != nil {
		return "", err
	}
	hidePhotoCraftCLI(cmd)
	var log photoCraftLog
	cmd.Stderr = &log
	if err := cmd.Run(); err != nil {
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return "", errors.New("PhotoCraft 转换超时，请确认工程大小和可用内存")
		case context.Canceled:
			return "", errors.New("已取消 PhotoCraft 转换")
		default:
			return "", errors.New(log.message(true))
		}
	}
	if !p.workFile(output, false) {
		return "", errors.New("PhotoCraft 未生成有效的输出文件")
	}
	if from == ".rw2" {
		return rawDiagnostics(string(log.data))
	}
	return log.message(false), nil
}
