# cloudphotos huawei

用 Go 开发的华为云图库命令行工具。云端直连处于实验阶段。以下命令使用仓库根目录构建的 `cloudphotos`。

核心功能包括浏览相册、组合筛选、查看元数据、查找重复照片、预览路径模板、增量导出与离线校验。人物、地点、标签和动态照片等功能按数据源能力开放。

## 本地整理

已有索引可以直接离线搜索、编辑和比较。所有命令共用一套参数。见[功能对照与使用示例](docs/features.md)。

```sh
cloudphotos huawei albums -s
cloudphotos huawei query --place 杭州 --only-photos --count
cloudphotos huawei query --near 30.259,120.139 --radius-km 2 --limit 10 --details
cloudphotos huawei edit --favorite --add-album 精选 --add-keyword 收藏
cloudphotos huawei add-locations --window 5m
cloudphotos huawei export ~/Pictures/Huawei --favorite --export-by-date --dry-run
```

`edit`、`timewarp`、`add-locations` 和 `sync` 默认预览，传入 `--apply` 才会写入当前 Profile 的本地 SQLite。批量操作前请检查选中数量。没有筛选条件时范围为全部在库项目。修改不写回华为云或原文件。JSON、XMP 旁车和详细报表可能包含拍摄坐标。

## 扫码登录

纯 Go 实现，无需安装浏览器。2026-12-20 已通过真实账号扫码登录和两次独立进程的远程会话校验。详见[扫码授权记录与验证范围](docs/qr-login.md)。

在项目根目录构建并运行：

```sh
go build -o cloudphotos ./cmd/cloudphotos
export PATH="$PWD:$PATH"
cloudphotos huawei auth login
cloudphotos huawei auth status --verify
```

默认先验证并复用当前 Profile 的会话。首次收到 401 会尝试重新初始化并复核。缺少会话或确认失效后才显示二维码，超时和服务端故障不会触发扫码。指定 `--qr` 或 `--qr-png` 可强制重新登录。在华为手机上打开「设置 → 华为账号 → 扫一扫」，扫描终端二维码并确认。过期后会自动换码，按 Ctrl+C 取消。

如果终端显示不完整，运行 `cloudphotos huawei auth login --qr-png`，打开提示路径中的临时图片。换码时请打开新路径，程序在换码和正常退出时清理旧图片。请勿分享二维码或登录日志。

账号通过远程校验后才会保存会话。`auth logout` 仅移除当前 Profile 的会话。

## 本地存储

默认目录为 `$HOME/.cloudphotos/huawei/`。用 `--config-dir` 可覆盖该目录。额外的 Profile 使用 `profiles/<名称>/` 隔离会话、图库和预览，共用地名库。

| 路径 | 内容 |
|---|---|
| `session.json` | Cookie 和 CSRFToken，权限 0600 |
| `catalog.sqlite` | 图库索引、照片 EXIF、GPS 和中英文地址 |
| `thumbnail/` | 缩略图和视频封面 |
| `cache/large/` | 大图预览 |
| `cache/` | GeoNames 下载包、临时二维码和预览写入临时文件 |

用户指定的导出文件、备份清单及断点续传文件仍随目标目录保存，便于离线校验和同盘提交。

## 用法

登录成功后自动同步照片与视频清单，再分段读取照片 EXIF 和视频 GPS，写入本地 SQLite。再次登录会检查图库变化，并按文件摘要复用元数据。首次扫描可能耗时数小时、产生数 GiB 流量，可以按 Ctrl+C 暂停。用 `auth login --skip-gps` 只同步清单，或用 `auth login --skip-scan` 只登录。

索引建立后可离线浏览相册和筛选照片。导出前建议先加 `--dry-run` 预览。详见[图库读取、分页与原图校验](docs/gallery.md)。以下命令假设可执行文件已在 PATH 中。

```sh
cloudphotos huawei auth login
cloudphotos huawei info
cloudphotos huawei places
cloudphotos huawei query --place 杭州 --details
cloudphotos huawei export ~/Pictures/Hangzhou --place 杭州市 --only-photos --dry-run
cloudphotos huawei albums
cloudphotos huawei query --album '相机' --year 2025 --format jsonl
cloudphotos huawei export ~/Pictures/Huawei --album '相机' --year 2025 --sidecar json --dry-run
cloudphotos huawei export ~/Pictures/Huawei --album '相机' --year 2025 --sidecar json --update
cloudphotos huawei verify ~/Pictures/Huawei
```

视频定位的字段、读取顺序及原文件抽查结果见[视频 GPS 来源](docs/gallery.md#视频-gps-来源)。

GPS 中断时可执行 `cloudphotos huawei scan --gps-only` 续扫。中国省市区县按内置边界离线匹配。全球城市和国家使用 [gps2city](https://github.com/longbai/cloudphotos/tree/main/gps2city) 共享地名库。

## 先看缩略图，再按 ID 看大图

已有云图库索引时直接查询 SQLite，无需先登录。以下示例先按地点筛选，再从返回的 `items` 中选一个 ID。

```sh
cloudphotos huawei query --address Chumphon --only-photos --count
cloudphotos huawei some --address Chumphon --only-photos --newest-first --limit 12 --offset 0 --json
cloudphotos huawei thumb --large --id "$ID" --json
```

`some` 和 `thumbnail` 都是 `thumb` 的别名。每页默认 12 项，最多 100 项。用 `items[].path` 查看 JPEG，视频只显示封面。大图需要指定 ID，可重复传入 `--id`。两档预览均不会下载原件。

整页命中缓存时可离线查看。缺图时程序会验证已有会话并下载缺少的预览。若缺少会话或验证确认失效，运行 `auth login --skip-scan` 后重试。退出登录会保留本地索引和 Profile 下的 `thumbnail/` 和 `cache/large/` 缓存。

## 按城市和国家查找

首次云端 GPS 扫描、地名查坐标、坐标反查或按地名查半径时会自动初始化地名库。普通地点查询直接读取图库索引。已有图库可直接执行 `address init`，无需重新登录。初始化优先复用现有库，新建时使用指定的本地文件或`cache/cities15000.zip`，缺少缓存才下载 [GeoNames 全球城市包](https://download.geonames.org/export/dump/)。指定本地文件时可用 `address init /path/to/cities15000.zip` 或 `auth login --address-file /path/to/cities15000.zip`。

```bash
cloudphotos huawei address init
cloudphotos huawei query --address 泰国 --only-photos --count
cloudphotos huawei query --address "Kuala Lumpur" --details --json
cloudphotos huawei address lookup 曼谷
cloudphotos huawei address reverse 13.75398,100.50144
cloudphotos huawei query --address Bangkok --radius-km 10 --only-photos
cloudphotos huawei address import /path/to/TH.zip
cloudphotos huawei address import /path/to/MY.zip
cloudphotos huawei address import /path/to/places.csv
cloudphotos huawei address refresh --profile other
```

`--address` 精确查图库索引中的城市、国家或自定义地点。加 `--radius-km` 时先把名称或别名解析为坐标，再按球面距离筛选。同名点可用 `address lookup` 查看，再选 `--near 纬度,经度`。`--place` 保留已有地名子串匹配。全球城市按 25 公里内最近的居民点估算，边境、郊区和海岛可能误判或无匹配。中文别名不完整，英文栏可能为当地名称转写。参见[数据与索引说明](docs/gallery.md)。

无需指定数据库。默认使用 `~/.cloudphotos/addresses.sqlite`，若该文件不存在且已有 `~/.cloudphotos/huawei/addresses.sqlite`，则原地复用旧库。已设置的 `HUAWEIPHOTOS_ADDRESS_DB` 或 `GPS2CITY_DB` 仍优先生效。显式使用 `--config-dir` 时在该目录隔离地址库。导入后自动更新当前 profile，其他 profile 可运行 `address refresh` 或等待下次 GPS 扫描。

只要照片主原件时，用 `--only-photos --original-only`。保留原始格式和字节，跳过编辑版、实况视频和 RAW 附件。原件质量无法确认时报告失败。导出目录仍保留本地校验清单。

```sh
cloudphotos huawei export ~/Pictures/Hefei/Huawei --place 合肥 --place Hefei --only-photos --original-only
```

以后重复执行 `scan` 和同一条 `export --update` 即可。前者刷新本地索引，后者根据该目录的导出记录补齐文件。查询和校验可以离线运行。

已有官网下载的 ZIP 或手机拷出的目录时，可独立建库，无需登录：

```sh
cloudphotos huawei --profile offline import ~/Downloads/gallery.zip --digest
cloudphotos huawei compare default offline
cloudphotos huawei --profile offline info
cloudphotos huawei --profile offline export ~/Pictures/HuaweiOffline --update
```

设计借鉴 [osxphotos](https://github.com/RhetTbull/osxphotos) 的查询、路径模板和增量导出。云端访问只读。跨库同步只影响本地元数据。

[项目仓库](https://github.com/longbai/cloudphotos/tree/main/huawei)


## GPS 并发设置

`auth login` 和 `scan` 默认使用 2 路并发读取 GPS。可用环境变量设置默认值，命令行参数优先。取值为 1 到 12 的整数，1 使用逐文件模式。设置在启动命令时生效。中断后可从 SQLite 里记录的进度续扫。

```sh
export HUAWEIPHOTOS_GPS_WORKERS=2
cloudphotos huawei auth login
cloudphotos huawei scan --gps-only --gps-workers 2
```

## 相机和镜头

已有云端索引可直接运行 `cloudphotos huawei scan --gps-only` 补读照片，包括已有坐标的照片。首次补扫会产生原件读取流量。成功检查过的同一版本无需重复读取。用 `cloudphotos huawei info --json` 查看 `with_camera`、`with_lens` 和 `exif_pending`。

`cloudphotos huawei query --only-photos --details --json` 可离线查看经纬度、地址和 `exif`。照片提供时，记录相机厂商和型号（Make、Model）、镜头厂商和型号（LensMake、LensModel）、焦距（毫米）、光圈、曝光时间（秒）、ISO、拍摄时间和时区偏移。缺失字段省略。SQLite 的 `photo_exif` 表按 `gps_cache.key` 关联，`data` 为 JSON，JSON null 表示已检查但未读到这些字段。
