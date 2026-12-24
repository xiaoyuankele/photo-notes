package editing

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
)

// PhotoCraft 0.24.6 can report success after substituting the camera JPEG.
// Require its affirmative sensor development note as well as a U16 document.
// Never copy the original diagnostics (paths, camera metadata) to the UI.
func rawDiagnostics(log string) (string, error) {
	var developed, uncalibrated, color, adjustments, levels, other bool
	for line := range strings.SplitSeq(strings.ToLower(log), "\n") {
		msg := strings.TrimSpace(line)
		switch {
		case strings.Contains(msg, "not the raw sensor data") || strings.Contains(msg, "preview instead"):
			return "", errors.New("PhotoCraft 只能读取这张 RW2 的内嵌预览，未创建编辑工程。可改用配对 JPEG")
		case !strings.HasPrefix(msg, "warning: "):
			continue
		case strings.HasPrefix(msg, "warning: rw2 ") && strings.Contains(msg, " developed with default settings (") && strings.Contains(msg, ") into 16-bit prophoto rgb"):
			developed = true
		case strings.Contains(msg, "no colour calibration"), strings.Contains(msg, "no color calibration"):
			uncalibrated = true
		case strings.Contains(msg, "correction opcodes"):
			adjustments = true
		case strings.Contains(msg, "colour"), strings.Contains(msg, "color"), strings.Contains(msg, "profile"), strings.Contains(msg, "white balance"):
			color = true
		case strings.Contains(msg, "white level"), strings.Contains(msg, "black level"):
			levels = true
		default:
			other = true
		}
	}
	if !developed {
		return "", errors.New("无法确认 PhotoCraft 已从 RW2 传感器数据显影，已停止创建工程")
	}
	var warnings []string
	if uncalibrated {
		warnings = append(warnings, "缺少机身色彩校准，请与直出 JPEG 核对颜色")
	} else if color {
		warnings = append(warnings, "机身色彩校准可能不完整，请与直出 JPEG 核对颜色")
	}
	if adjustments {
		warnings = append(warnings, "PhotoCraft 未应用部分 RAW 校正，请检查画面边缘")
	}
	if levels {
		warnings = append(warnings, "显影使用了估算电平，请检查高光和暗部")
	}
	if other {
		warnings = append(warnings, "PhotoCraft 提示显影存在兼容性限制，请核对结果")
	}
	return strings.Join(warnings, "。"), nil
}

// VerifyRW2Project checks the CLI-generated, single-image import before it is
// published. Do not unpack photos, tiles or any archive paths to the file system.
func VerifyRW2Project(ctx context.Context, project string) (width, height int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	invalid := errors.New("无法验证 RW2 工程，请检查 PhotoCraft 版本和导出结果")
	info, err := os.Lstat(project)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return 0, 0, invalid
	}
	f, err := os.Open(project)
	if err != nil {
		return 0, 0, invalid
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return 0, 0, invalid
	}
	z, err := zip.NewReader(f, current.Size())
	if err != nil || len(z.File) > 65535 {
		return 0, 0, invalid
	}
	const limit = 8 << 20 // Newly developed, single-layer manifests are typically a few KiB.
	var manifest *zip.File
	for _, entry := range z.File {
		if entry.Name != "manifest.json" {
			continue
		}
		if manifest != nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > limit || entry.CompressedSize64 > limit || entry.Flags&1 != 0 {
			return 0, 0, invalid
		}
		manifest = entry
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	if manifest == nil {
		return 0, 0, invalid
	}
	r, err := manifest.Open()
	if err != nil {
		return 0, 0, invalid
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(data) > limit || uint64(len(data)) != manifest.UncompressedSize64 {
		return 0, 0, invalid
	}
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	var m struct {
		Document struct {
			Mode, Depth string
			Size        struct{ Width, Height int }
		}
	}
	if json.Unmarshal(data, &m) != nil {
		return 0, 0, invalid
	}
	doc := m.Document
	if doc.Depth != "U16" || doc.Mode != "Rgb" {
		return 0, 0, errors.New("RW2 工程未保留 16 位 RGB，已停止创建工程")
	}
	w, h := doc.Size.Width, doc.Size.Height
	if w <= 0 || h <= 0 || w > 120_000_000/h {
		return 0, 0, errors.New("RW2 显影尺寸无效或超过 1.2 亿像素")
	}
	return w, h, nil
}
