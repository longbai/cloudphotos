# cloudphotos

用一个命令查询、预览和导出 [iCloud 网页照片库](apple/README.md)、[macOS 原生 Apple 照片](apple2/README.md)、[百度网盘相机相册](baidu/README.md)、[华为云图库](huawei/README.md)、[OPPO 云相册](oppo/README.md) 和 [小米云相册](xiaomi/README.md)。命令格式为 `cloudphotos <apple|apple2|baidu|huawei|oppo|xiaomi> <操作> [参数]`（`apple2` 仅在 macOS 可用，Linux/Windows 仅提供纯 Go 跨平台的 `apple`）。各厂商均不回写云端图库。

## 构建与安装

仓库使用 Go 1.27.5 或更高版本。在根目录执行以下命令。

```sh
CGO_ENABLED=0 go build -o cloudphotos ./cmd/cloudphotos
mkdir -p "$HOME/.local/bin"
ln -s "$PWD/cloudphotos" "$HOME/.local/bin/cloudphotos"
export PATH="$HOME/.local/bin:$PATH"
cloudphotos --help
cloudphotos apple --help
cloudphotos apple2 --help  # 仅 macOS
cloudphotos baidu --help
cloudphotos huawei --help
cloudphotos oppo --help
cloudphotos xiaomi --help
```

## 只读和自动更新

各端只读取相册、照片和元数据。拍摄坐标取自图库或原件的元数据。已有坐标可反查地名，缺失坐标保留为空。程序不获取设备的实时位置，也不根据相邻照片推算位置。

查询、预览和导出前自动检查一次图库。华为先核对版本和数量，Apple（iCloud 网页）、百度、OPPO 和小米分页核对清单。同一平台和账号内，云端照片和视频按资产 ID 匹配。移动相册或改名会更新清单，已读取的元数据和预览仍可复用。不同 ID 即使内容相同也分别处理。若原件被替换但 ID 未变，缓存可能仍显示旧信息。新增 ID 和未完成的读取会补查。Apple2（仅 macOS）每次打开系统照片库，iCloud 更新进度由系统管理。无需手动同步。

云端刷新失败时会在标准错误提示，并在有可用索引时继续读取。账号不匹配时停止。仅查看缓存用 `thumb --local-only`。离线目录和 ZIP 通过 `scan` 重新建索引。

## 图库隔离和并发查询

Apple2（仅 macOS）读取系统 Photos 图库和原生地点索引。Apple（iCloud 网页）、百度、华为、OPPO 和小米 各自读取 `~/.cloudphotos/<厂商>/catalog.sqlite`。只有地名数据共用 `~/.cloudphotos/addresses.sqlite`。厂商之间没有跨库关联。

```sh
cloudphotos oppo query --address 北京 --only-photos --count --json
cloudphotos query --providers apple,baidu,huawei,oppo,xiaomi --address 北京 --only-photos --count --json
```

`--address` 精确匹配地点或国家，`--place` 匹配地名子串。并发命令只读取所选厂商的默认图库，结果按厂商分组，`--limit` 对每家分别生效。某个图库不可用时，其他结果仍会返回，错误写入标准错误，退出码为 4。

百度、华为、OPPO 和小米 共用下载和校验逻辑。支持离线来源的厂商使用 `cloudphotos-index.json` 描述本地文件，导出清单位于 `DEST/.cloudphotos/manifest.sqlite`。分厂商选择导出目录，旧版清单不会自动迁移。

## 云账号与本地目录

`--profile` 选择当前云厂商下的一套本地配置，包括登录会话、图库索引和预览缓存。省略参数等同于 `--profile default`。`default` 是本地配置名，实际账号取决于你登录时使用的账号。切换到其他配置后，下次省略参数仍会使用 `default`。

同一厂商的不同账号请分别指定配置名。下面用 `work` 登录第二个账号并统计在北京拍摄的照片。将 `V` 设为使用的云厂商命令名，查询、预览和导出时沿用登录时的配置名。

```sh
V=oppo
cloudphotos "$V" --profile work auth login
cloudphotos "$V" --profile work query --address 北京 --only-photos --count
```

默认存储结构如下。目录按需创建，登录凭证保存在各自配置的 `session.json`，浏览器目录按需创建。

```text
~/.cloudphotos/
├── addresses.sqlite          共享地名库
├── cache/
│   └── cities15000.zip       地名数据下载缓存
└── <厂商>/                   每个厂商独立，根目录存放 default 配置
    ├── session.json
    ├── catalog.sqlite        图库索引
    ├── thumbnail/            缩略图
    ├── cache/large/          大图预览
    └── profiles/
        └── work/             额外配置
            ├── session.json
            ├── catalog.sqlite
            ├── thumbnail/
            └── cache/large/
```

不同厂商下同名的配置彼此独立。系统照片库用 `--library` 指定路径，原件导出到命令指定的目标目录。

## 查询、选片和原件导出

```sh
cloudphotos apple list --json
cloudphotos baidu list --json
cloudphotos huawei list --json

V=apple  # 或 baidu、huawei、oppo、xiaomi
cloudphotos "$V" info --json
cloudphotos "$V" query --place 北京 --only-photos --count --json
cloudphotos "$V" query --place 北京 --from 2025-01-01 --before 2026-01-01 --limit 12 --json
cloudphotos "$V" thumb --place 北京 --only-photos --limit 12 --offset 0 --json
cloudphotos "$V" thumb --large --id "$ID" --json
cloudphotos "$V" export "$DEST" --id "$ID" --original-only --dry-run --json
```

`ID` 来自该厂商查询返回的 `items[].id`，`DEST` 为独立的本地导出目录。常用参数包括可重复的 `--id` 或 `--uuid`、`--uuid-from-file`、`--album`、`--place`、`--only-photos`、`--only-movies`、`--favorite`、`--newest-first` 和 `--limit`。日期含 `--from` 当天，不含 `--before` 当天。`uuid` 每行打印一个匹配 ID，Apple2（macOS 原生）当前选中项用 `uuid --selected`。

| 操作 | 共同 JSON 字段 |
| --- | --- |
| `info` | `assets`、`photos`、`videos` |
| `list`、`albums`、`places`、`keywords`、`persons`、`labels` | `count`、`items`，列表内容随来源而异 |
| `query` | `count`、`items[].id/name/type/taken_local`，`--count` 只统计 |
| `thumb`（别名 `some`、`thumbnail`） | `total`、`offset`、`count`、`failed`、`items[].id/path/cached/error` |
| `export DEST` | `dest`、`summary.plan`、`summary.written/skipped/failed`，Apple2 另有 `summary.missing` |

缩略图优先复用缓存。`--local-only` 禁止联网补图。**iCloud 网页照片库（`apple`）的 `thumb` 和 `thumb --large` 都使用云端 JPEG 缩略图**，不会在本地缩放，也不会在缩略图缺失时下载原件。需要完整分辨率时，请用 `export` 导出原件。

原件保持原格式，`--original-only` 跳过编辑版、实况配对视频和 RAW 附件。转换请在导出后用外部程序处理。以下导出命令按来源选择。

```sh
cloudphotos apple export "$DEST" --id "$ID" --original-only --json
cloudphotos apple2 export "$DEST" --id "$ID" --original-only --download-missing --exportdb --json  # 仅 macOS
cloudphotos baidu export "$DEST" --id "$ID" --original-only --json
cloudphotos huawei export "$DEST" --id "$ID" --original-only --json
cloudphotos oppo export "$DEST" --id "$ID" --original-only --json
cloudphotos "$V" verify "$DEST" --json
```

- Apple（iCloud 网页）支持 macOS、Linux 与 Windows。先在 iCloud 设置中开启「通过网页访问 iCloud 数据」，再运行 `cloudphotos apple auth login`。中国大陆账号可加 `--china`。需要双重认证时，在受信任设备上允许登录，再在终端输入六位验证码。收不到通知时，可在验证码提示处输入 `sms` 请求短信。后续查询复用已保存的会话。详见[iCloud 网页照片库](apple/README.md)。
- Apple 登录后默认建立索引。使用 `--skip-scan` 只登录，首次查询前需运行 `cloudphotos apple scan`。扫描时按需读取原件中的 EXIF，将相机、镜头、ISO、光圈、曝光时间、焦距、拍摄时间和 GPS 等信息分列写入默认配置的 `~/.cloudphotos/apple/catalog.sqlite` 的 `assets` 表。缺失字段留空。用 `cloudphotos apple query --only-photos --details --json` 查看。
- Apple2（仅 macOS）用 `--library` 指定本地图库。iCloud 原件补取和预览需要 macOS 的 PhotoKit 权限。普通构建按需调用 swiftc，macOS 发行包带预编译辅助程序。详见[macOS 原生 Apple 照片](apple2/README.md)。
- 小米用 `cloudphotos xiaomi auth login` 在终端显示二维码，用小米手机扫码确认后自动建立索引。详见[小米云相册](xiaomi/README.md)。
- 百度用 `cloudphotos baidu auth login` 直接在终端显示官网二维码，无需浏览器。用百度网盘 App 扫码确认。只读取网盘根目录下各设备的 `来自: 设备名/DCIM/Camera` 相册，也支持全角冒号。
- 华为首次使用可执行 `cloudphotos huawei auth login`。地名反查使用 [gps2city](gps2city/)。
- OPPO 仅在首次或重新登录时使用 macOS 或 Linux 上的独立 Chrome 配置。登录后的扫描、预览与下载全部使用 Go。运行 `cloudphotos oppo auth login`，用 OPPO 手机扫描终端二维码并确认，在专用 Chrome 窗口完成相册授权。窗口自动关闭后由 Go 扫描。
- 百度、华为、OPPO 和小米 会从原件读取 EXIF 和视频定位，保存地址、相机、镜头等信息。使用 `query --details --json` 查看。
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
