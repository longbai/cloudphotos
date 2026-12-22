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

## 只读和自动更新

三端只读取相册、照片和元数据。拍摄坐标取自图库或原件的元数据。已有坐标可反查地名，缺失坐标保留为空。程序不获取设备的实时位置，也不根据相邻照片推算位置。

查询、预览和导出前自动检查一次图库。华为先核对版本和数量，OPPO 分页核对清单。新增和变更的文件会补读元数据，未完成的读取会重试。Apple 每次打开系统照片库，iCloud 更新进度由系统管理。无需手动同步。

云端刷新失败时会在标准错误提示，并在有可用索引时继续读取。账号不匹配时停止。仅查看缓存用 `thumb --local-only`。离线目录和 ZIP 通过 `scan` 重新建索引。

## 图库隔离和并发查询

Apple 读取系统 Photos 图库和原生地点索引。华为和 OPPO 分别读取 `~/.cloudphotos/huawei/catalog.sqlite` 和 `~/.cloudphotos/oppo/catalog.sqlite`。只有地名数据共用 `~/.cloudphotos/addresses.sqlite`。厂商之间没有跨库关联。

```sh
cloudphotos oppo query --address 合肥 --only-photos --count --json
cloudphotos query --providers apple,huawei,oppo --address 合肥 --only-photos --count --json
```

`--address` 精确匹配地点或国家，`--place` 匹配地名子串。并发命令只读取所选厂商的默认图库，结果按厂商分组，`--limit` 对每家分别生效。某个图库不可用时，其他结果仍会返回，错误写入标准错误，退出码为 4。

华为和 OPPO 共用下载和校验逻辑。使用 `cloudphotos-index.json` 描述离线来源，导出清单位于 `DEST/.cloudphotos/manifest.sqlite`。分厂商选择导出目录，旧版清单不会自动迁移。

## 华为和 OPPO 多账号

华为和 OPPO 都支持 `--profile`。只有一个账号时可省略，默认使用 `default`。同一厂商有第二个账号时，可以给它起个本地名称，例如 `work`。首次登录时用第二个账号扫码，之后查询、预览和导出都带上同一个名称。省略参数会回到默认账号。

```sh
# 用第二个 OPPO 账号登录，统计在合肥拍摄的照片
cloudphotos oppo --profile work auth login
cloudphotos oppo --profile work query --address 合肥 --only-photos --count

# 华为账号需要单独登录
cloudphotos huawei --profile work auth login
cloudphotos huawei --profile work query --address 合肥 --only-photos --count
```

两个 `work` 的登录凭证、图库索引和预览缓存分别位于 `~/.cloudphotos/oppo/profiles/work/` 和 `~/.cloudphotos/huawei/profiles/work/`。地名库仍然共用。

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
- 华为首次使用可执行 `cloudphotos huawei auth login`。地名反查使用 [gps2city](gps2city/)。
- OPPO 仅在首次或重新登录时使用 macOS 或 Linux 上的独立 Chrome 配置。登录后的扫描、预览与下载全部使用 Go。运行 `cloudphotos oppo auth login`，用 OPPO 手机扫描终端二维码并确认，在专用 Chrome 窗口完成相册授权。窗口自动关闭后由 Go 扫描。
- 华为和 OPPO 会从原件读取 EXIF 和视频定位，保存地址、相机、镜头等信息。使用 `query --details --json` 查看。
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
