# 摄影手记 · Photo Notes

把喜欢的画面留给下一次拍摄。

摄影手记是一款本地优先的摄影桌面应用。收录让你停下来的画面，写下喜欢它的原因。回看自己的照片时，可以把当初的参考放在手边，比较相邻两帧的差别，记下为什么留下这一张。

## 一次从参考到选片的练习

1. 在「资料库」打开作者主页。拖入一组参考图或粘贴截图，补充出处，选一张作封面。
2. 把几组作品加入同一块灵感板。例如「窗边的人像」，可以再按光线或视线方向分组。
3. 勾选两组作品并排对照。先看人物的眼神，再看现场最亮的地方，观察它们如何引导视线。
4. 点「用作选片参考」，在选片台关联一次拍摄。用左右键切换，按 1 入选、2 备选、3 暂缓、0 重置。写下取舍理由，下次打开可以接着选。

[桌面版上手与数据恢复](docs/桌面版上手.md) · [开源组件与第三方声明](docs/开源组件.md)

## 数据与隐私

- 原片保留在你选择的文件夹中。软件读取 JPEG / PNG，本地生成浏览预览。暂不支持 RAW 显影。
- 资料、分组与选片记录保存在本机 SQLite，参考预览单独存放。工作区 ZIP 包含笔记、预览和私人路径，原片需要另行备份。
- 新工作区使用 [示例资料](examples/library.json)。升级已有工作区时沿用原数据目录，不会用示例覆盖笔记。
- 用环境变量 `PHOTO_NOTES_HOME` 指定独立测试目录。请勿将个人资料、原片、缓存、备份或本机配置提交到仓库。

## 从源码运行

项目采用 Go、Wails 3、React、TypeScript 和 SQLite。开发时使用 Go 1.26.5、Node.js 24 与 npm。Windows 需要 WebView2 Runtime，打包脚本还需要 PowerShell 7 和 Python 3.10 或更新版本。

在项目根目录执行以下命令。Go 会嵌入编译好的界面，首次运行前需先构建前端。

```sh
npm --prefix frontend ci --ignore-scripts
npm --prefix frontend run build
go run .
```

### 打包

Windows x64 可用以下脚本生成程序和便携 ZIP。默认输出到 `release/`，其中包含使用说明和第三方声明。

```powershell
pwsh -File tools/build-windows.ps1
```

macOS 测试包可运行 `python tools/build_macos.py` 构建。Apple Silicon 与 Intel 版本仅完成交叉构建和归档检查，未做开发者签名、公证及 Mac 实机验证。

### 测试

先构建前端，再执行以下命令。测试使用独立样本和临时数据库。

```sh
go test ./...
go vet ./...
python -B -m unittest discover -s tests
```

## 项目结构

| 位置 | 内容 |
| --- | --- |
| `frontend/src/` | 资料库、作者主页、灵感板、对照和选片界面 |
| `internal/catalog/` | 资料、分组、导入与校验 |
| `internal/photos/` | 图库索引、预览、重定位与选片历史 |
| `main.go`、`storage.go`、`images.go`、`restore.go` | 桌面入口、资源访问、图片收录和备份恢复 |
| `tools/` | 构建工具、只读盘点和旧版离线页生成工具 |
