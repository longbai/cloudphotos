# cloudphotos

用一个命令查询、预览和导出 [Apple 照片与 iCloud](apple/README.md)、[华为云图库](huawei/README.md) 和 [OPPO 云相册](oppo/README.md)。命令格式为 `cloudphotos <apple|huawei|oppo> <操作> [参数]`。三个厂商均不回写云端图库。

## 构建与安装

仓库使用 Go 1.27.5 或更高版本。在根目录执行以下命令。

```sh
CGO_ENABLED=0 go build -o cloudphotos ./cmd/cloudphotos
mkdir -p "$HOME/.local/bin"
ln -s "$PWD/cloudphotos" "$HOME/.local/bin/cloudphotos"
export PATH="$HOME/.local/bin:$PATH"
cloudphotos --help
cloudphotos apple --help
cloudphotos huawei --help
cloudphotos oppo --help
```

原有两个独立 CLI 入口已移除。旧脚本应改用 `cloudphotos apple` 或 `cloudphotos huawei`，并更新 JSON 读取方式。原有索引、授权会话与导出清单仍使用原路径。

## 查询、选片和原件导出

```sh
cloudphotos apple list --json
cloudphotos huawei list --json

V=apple  # 或 huawei、oppo
cloudphotos "$V" info --json
cloudphotos "$V" query --place 合肥 --only-photos --count --json
cloudphotos "$V" query --place 合肥 --from 2025-01-01 --before 2026-01-01 --limit 12 --json
cloudphotos "$V" thumb --place 合肥 --only-photos --limit 12 --offset 0 --json
cloudphotos "$V" thumb --large --id "$ID" --json
cloudphotos "$V" export "$DEST" --id "$ID" --original-only --dry-run --json
```

`ID` 来自该厂商查询返回的 `items[].id`，`DEST` 为独立的本地导出目录。常用参数包括可重复的 `--id` 或 `--uuid`、`--uuid-from-file`、`--album`、`--place`、`--only-photos`、`--only-movies`、`--favorite`、`--newest-first` 和 `--limit`。日期含 `--from` 当天，不含 `--before` 当天。`uuid` 每行打印一个匹配 ID，Apple 当前选中项用 `uuid --selected`。

| 操作 | 共同 JSON 字段 |
| --- | --- |
| `info` | `assets`、`photos`、`videos` |
| `list`、`albums`、`places`、`keywords`、`persons`、`labels` | `count`、`items`，列表内容随来源而异 |
| `query` | `count`、`items[].id/name/type/taken_local`，`--count` 只统计 |
| `thumb`（别名 `some`、`thumbnail`） | `total`、`offset`、`count`、`failed`、`items[].id/path/cached/error` |
| `export DEST` | `dest`、`summary.plan`、`summary.written/skipped/failed`，Apple 另有 `summary.missing` |

缩略图优先复用缓存。`--local-only` 禁止联网补图。原件保持原格式，`--original-only` 跳过编辑版、实况配对视频和 RAW 附件。转换请在导出后用外部程序处理。以下导出命令按来源选择。

```sh
cloudphotos apple export "$DEST" --id "$ID" --original-only --download-missing --exportdb --json
cloudphotos huawei export "$DEST" --id "$ID" --original-only --json
cloudphotos oppo export "$DEST" --id "$ID" --original-only --json
cloudphotos "$V" verify "$DEST" --json
```

- Apple 用 `--library` 指定本地图库。iCloud 原件补取和预览需要 macOS 的 PhotoKit 权限。普通构建按需调用 swiftc，macOS 发行包带预编译辅助程序。
- 华为用 `--profile` 选择索引，首次使用可执行 `cloudphotos huawei auth login`。日常查询读取本地索引。地名反查使用 [gps2city](gps2city/)。华为编辑仅作用于本地索引。
- OPPO 仅在首次或重新登录时使用 macOS 或 Linux 上的独立 Chrome 配置。登录后的扫描、预览与下载全部使用 Go。运行 `cloudphotos oppo auth login`，用 OPPO 手机扫描终端二维码并确认，在专用 Chrome 窗口完成相册授权。窗口自动关闭后由 Go 扫描。
- 华为和 OPPO 会从原件读取 EXIF 和视频定位，保存地址、相机、镜头等信息。已有索引用 `scan --gps-only` 补扫，使用 `query --details --json` 离线查看。
- 厂商缓存位于 `~/.cloudphotos/<厂商名>/`。

## Codex 技能

只安装 [cloudphotos](skills/cloudphotos/SKILL.md) 一个技能。安装后可用 `$cloudphotos` 指定图库和任务。

```sh
mkdir -p "${CODEX_HOME:-$HOME/.codex}/skills"
ln -s "$PWD/skills/cloudphotos" "${CODEX_HOME:-$HOME/.codex}/skills/cloudphotos"
```

## 验证与发布

```sh
go test ./...
go vet ./...
scripts/build.sh
scripts/package-macos.sh arm64
scripts/package-macos.sh amd64
```

发行文件位于 `dist/`。查看补全脚本可运行 `cloudphotos completion zsh`。
