# 华为云图库读取与导出

命令行复用当前 Profile 中经华为云空间验证的会话。扫描先获取清单，再读取定位所需的原文件片段，不将媒体保存到磁盘。小于分段长度的文件可能被完整读取。显式使用 `scan --digest` 时，会对没有云端摘要、也没有可复用本地摘要的资源下载并计算摘要。

## 请求流程

依据 2026-12-20 的华为云空间网页脚本及只读请求。网页接口可能随服务端更新。不要把会话文件、原始响应、下载链接或私人目录清单提交到仓库。

| 阶段 | 接口 | 客户端处理 |
| --- | --- | --- |
| 身份 | `/html/getHomeData` | 检查账号与保存的会话一致。导出时还要检查索引绑定。 |
| 相册 | `/album/queryAlbumInfo` | 读取相册 ID 和名称。相册名可能重复，选取时优先使用 ID。收到无法处理的分页标记时中止。 |
| 统计 | `/album/galleryStatInfo` | 获取照片数、视频数与图库版本，结束前重新核对。 |
| 分页 | `/album/getSimpleFile` | 按照片和视频两组读取，类型分别是 1 和 2。各组从 0 开始，按实际返回条数推进 currentNum，每页最多 1,000 条。 |
| 详情 | `/album/queryCloudFileName` | 根据唯一 ID 与相册 ID 批量读取文件名、大小、收藏、时间和 SHA-256。详情顺序可能不同，按 ID 关联。 |
| 下载准备 | `/proxyserver/driveFileProxy/preProcess` | 在同一临时会话中完成 GET 下载准备，遵循响应中的 Cookie 更新。 |
| 图片预览和视频封面 | `/album/getSingleUrl` | 先通过 `queryCloudFileName` 核对文件信息。每批最多 12 项，类型 1 请求 350 档缩略图，类型 2 请求 1920 档大图。两路并发下载并校验 JPEG，失败时不回退到原件。 |
| 单文件下载 | `/album/getSingleUrl` | 请求类型 0，通过会话访问原文件。链接仅在内存中使用。 |

第一批尚有后续数据时也曾返回 `hasMore=false`。因此分页终点使用服务器分类计数。检测到提前空页、重复 ID、详情不全、图库版本变化时，不发布本次快照。重跑 `scan` 从头开始。只读请求遇到临时网络错误、限流或截断响应时最多重试三次。

## 登录同步与定位

- `auth login` 在验证和保存会话后自动同步。第一次建立完整清单。后续登录和每次读取图库前检查图库版本与照片、视频计数，均匹配时跳过清单下载。版本缺失、变化或旧数据库首次升级时重新分页核对，按唯一 ID 识别新增项目，保留已消失项目的缺失标记。`scan` 可以主动刷新全量清单。
- `auth login --skip-scan` 仅登录。`auth login --skip-gps` 和 `scan --skip-gps` 不为定位请求原文件。清单发布后可随时 Ctrl+C 暂停定位扫描，使用 `scan --gps-only` 继续。会话过期时重新登录即可。可另开终端运行 `info` 检查进度。
- 云端坐标优先。JPEG 检查文件头的 EXIF/TIFF。HEIC/HEIF 先读 16 KiB 文件头，必要时扩展到 128 KiB。解析 `meta/iinf/infe` 找到 Exif 项的 ID，按 `iloc` 指定的偏移和长度分段读取，解析 TIFF 的 GPS 信息。单次请求最多 128 KiB，Exif 总量上限 2 MiB。仍未找到坐标时再兼容检查文件头尾。旧版本只看文件首尾，会漏掉文件中部的 Exif。新版 HEIC/HEIF 使用独立缓存版本，原有有效坐标继续保留。
- 只补查某段行程可运行 `cloudphotos huawei scan --gps-only --from 2026-10-30 --before 2026-11-02 --gps-workers 2`。起始日包含，结束日不包含，日期取自图库记录。去掉日期限制后继续补查全库。
- 每项单独提交到当前 Profile 的 SQLite。坐标和 EXIF 存入 `assets`，地址按经纬度缓存在本库的 `photo_addresses`。`metadata_key` 优先使用 SHA-256，缺少摘要时用文件 ID 和版本。成功但未检测到 GPS 的结果也会缓存。没有可靠版本时不跨扫描复用。网络错误不会当作无 GPS 缓存。注销会保留本地索引和坐标，请保护好数据库及包含定位信息的导出文件。
- `places` 列出已有地点。`query --place 杭州 --details --json` 可查看坐标与地址。`export ~/Pictures/Hangzhou --place 杭州 --update` 按同一条件导出。刷新后在本地按已保存地点名称的子串匹配。下载原件需要有效会话。
- [gps2city](https://github.com/longbai/cloudphotos/tree/main/gps2city) 使用 [AreaCity](https://github.com/xiangyuecn/AreaCity-JsSpider-StatsGov/releases/tag/2025.251231.260403) 简化边界估算中国行政区，仅在判断边界时把 WGS84 近似转换为 GCJ-02。边界可能有误差。
- 全球地名来自 [GeoNames](https://www.geonames.org/)（[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)）。导入时筛选居民点并建立别名和空间索引。紧凑包的别名无语言标记，中文栏选首个纯汉字别名，英文栏取 ASCII 地名，可能为转写。国家按最近点归属推断。城市和国家匹配均不提供精确行政边界或门牌地址。
- 可用 UTF-8 CSV 补充地标。表头为 `country,name_zh,name_en,latitude,longitude,aliases,radius_m`。国家为两位代码，别名以竖线隔开，均可省略。名称至少填一种。半径默认 500 米。坐标采用 WGS84。相同国家、中英文名及坐标再次导入会更新别名和半径。
- 共享库只包含地名数据。每个图库按坐标在自己的 `photo_addresses` 表保存 `address_zh`、`address_en`、`country_zh`、`country_en` 并分别建索引。未命中也缓存，地址库版本变化后重建。索引按原始照片 GPS 创建，手动修改位置后可用 `--near` 按新坐标查询。

## 视频 GPS 来源

优先检查华为云文件详情 `/album/queryCloudFileName` 的 `latitude`、`longitude`，其次复用本机同版本照片的定位记录，缺少结果再读取原视频。云端的 `country`、`province`、`city`、`places` 只作为文字地点保留。手机端可在[华为相机设置](https://consumer.huawei.com/cn/support/content/zh-cn16070224/)开启地理位置记录，拍摄后在图库上滑查看。手机显示的位置与云端详情字段可能不同。

### 原文件里如何读位置

| 来源 | 核验方法和当前支持范围 |
| --- | --- |
| [Android MP4 用户数据](https://developer.android.com/reference/android/media/MediaMetadataRetriever#METADATA_KEY_LOCATION) 与 [Apple QuickTime 元数据](https://developer.apple.com/documentation/quicktime-file-format/location_metadata) | 识别 `©xyz`、`com.apple.quicktime.location.ISO6709` 等字段中常见的有符号十进制度文本。程序匹配文本格式，不要求字段名。 |
| [3GPP loci](https://ffmpeg.org/doxygen/trunk/movenc_8c_source.html#l05122) | 解码大端有符号 16.16 定点数，先经度、后纬度。只接受拍摄地角色 0，排除其他角色、非法范围和零坐标对。 |
| [GoPro GPMF](https://github.com/gopro/gpmf-parser) | 根据 [MP4 样本表](https://developer.apple.com/documentation/quicktime-file-format/sample-to-chunk_atom) 读取非分片 `gpmd` 轨道。对 `GPS5` 按 `SCAL` 还原数值，只接受 `GPSF` 为 2 或 3 的有效定位。图库保存第一个有效点，可能晚于开拍时间，不能代表完整路线。 |
| [XMP 中的 EXIF 扩展](https://developer.adobe.com/xmp/docs/xmp-namespaces/exif/)、其他轨道和外部数据 | 可另查 XMP 的 GPSLatitude、GPSLongitude，厂商的 GPS9、字幕、外置 GPX 等。当前程序没有通用解码这些来源。外置轨迹需校准时区和设备时间。不按相邻照片推算坐标。 |

云端扫描先检查文件头尾各最多 128 KiB。同一片段内优先使用 ISO 6709 文本，再查二进制 `loci`。仍未命中时，按 MP4 数据块长度跳过 `mdat`，检查 `moov` 中的 `udta`、`meta` 和可识别的 GoPro 轨道。为了限制流量，容器检查最多额外请求 12 次，每个元数据块最多检查 128 KiB。GoPro 仅支持能在探测窗口识别、轨道描述不超过 128 KiB 的常见布局，最多读取 512 个遥测样本、共 4 MiB。未命中不证明文件内没有位置。网络失败可续扫。

`assets.latitude` 和 `assets.longitude` 存储取到的坐标。地名库对坐标反查，结果进入 `photo_addresses`。城市名可能来自本地反查。现有 SQLite 没有逐文件记录取值来源，不能仅凭缓存判断原文件是否有 GPS。用户手动修改及时间推算的位置另存于 `local_edits`。

### 2026-12-21 交叉验证

对 5 个已定位及当时全部 34 个未定位的 MP4，核对云端详情、原文件容器、[FFprobe 的格式及轨道信息](https://ffmpeg.org/ffprobe.html)和独立遥测解码。39 个云端详情均未提供有效经纬度或地点文字。复核使用完整的非媒体数据块，按轨道偏移另取遥测包，未下载完整音视频。

| 样本 | 复核结果 |
| --- | --- |
| 已定位 5 个 | 均有 `©xyz` 和 `loci`，原索引逐一匹配 `©xyz`。FFprobe 读数匹配 `loci`。其中 4 个文件两种读数相差约 11 至 16 米，保留已有坐标。 |
| 原未定位 12 个 | 只有 `loci` 提供可识别的拍摄位置。角色均为 0，解码值与 FFprobe 四位小数结果一致。 |
| 原未定位 1 个 | GoPro 的 297 个遥测包中，前 187 个未锁定，随后 110 个含有效定位，共解出 1,999 个轨迹点。独立解码和 Go 读取器选出的首个有效点一致。 |
| 原未定位 21 个 | 未在检查范围找到可靠坐标。16 条 OpenHarmony `vid_maker_info` 轨道分别抽查首、中、尾样本，未识别常见位置标记。该检查未完整解码厂商私有格式。 |

旧版只搜索 ISO 6709 文本，因而漏掉了 13 个视频。本次仅回填已核验的 13 个缺失坐标。复查视频可用以下命令，默认 2 路并发。原件不变。

```sh
cloudphotos huawei scan --gps-only --only-movies --gps-workers 2
cloudphotos huawei query --only-movies --location --count
cloudphotos huawei query --only-movies --no-location --count
```

本次云端补扫时会话过期，已从核验过的临时元数据离线回填 13 项。其余 21 项保留待复查状态，未写入新版的空结果缓存。`--location` 和 `--no-location` 都会排除待复查项，统计时也要查看命令提示中的未知数量。

已有本地原件可独立核对。FFprobe 输出可能包含精确位置，请勿公开。带 `gpmd` 的轨道需另外解码样本，仅看标签可能漏掉轨迹。

```sh
ffprobe -v error -show_format -show_streams -of json "video.mp4"
```

[只读实时测试](../internal/source/video_gps_live_test.go)可对当前默认图库抽查云端字段、视频分段和本地坐标，采样上限为 5 个已定位及 40 个未定位 MP4。该测试不运行 FFprobe，补扫后样本也会变化。

```sh
go test -tags live ./internal/source -run '^TestLiveVideoGPS$' -count=1 -v
```

实现见[云端详情映射](../internal/source/cloud.go)、[分段读取](../internal/source/gps.go)、[容器读取](../internal/source/movie.go)、[遥测解码](../internal/source/gpmf.go)和[图库缓存](../internal/catalog/gps.go)。

## 建议用法

```sh
cloudphotos huawei auth status --verify
cloudphotos huawei scan
cloudphotos huawei info
cloudphotos huawei info --capabilities
cloudphotos huawei albums
cloudphotos huawei query --only-photos --newest-first --limit 10
cloudphotos huawei query --only-movies --count
cloudphotos huawei query --duplicate --count
```

根据相册列表选择 ID，先预览写入计划。以下示例使用环境变量 `ALBUM_ID` 指定相册。

```sh
cloudphotos huawei export ~/Pictures/Huawei --album-id "$ALBUM_ID" --require-original --update --dry-run
cloudphotos huawei export ~/Pictures/Huawei --album-id "$ALBUM_ID" --require-original --update
cloudphotos huawei verify ~/Pictures/Huawei
```

下载前重新比对文件大小和已知摘要。临时链接拒绝访问时重新申请一次。已有部分文件且源版本可确认时，从已有长度发起 Range 请求。若服务端返回完整数据流，跳过已写入前缀。导出提交前检查长度和可用的云端 SHA-256。后续 `verify` 仅使用本地备份及清单。

## 已知范围

- 普通个人图库。未覆盖共享相册、回收站和独立的动态照片配对组件。
- 文件名和日期取决于云端数据。没有明确拍摄时间时按云端 createTime 毫秒时间戳和当前电脑时区归档，可能与原始 EXIF 拍摄时间不同。
- 云端未返回人物、地点、关键词等可选字段时，不将这些字段标为已支持。查询以最近发布的完整本地快照为准。
- 样本校验不能证明所有文件均可下载。批量备份前应检查目标盘空间，并保留原始云端数据。

## 可选真实测试

下列测试要求本机已有默认 Profile 的有效会话，普通 `go test ./...` 不执行它们。第一个读取相册、最多两页元数据并对一个小文件分段下载校验。第二个需要已完成的本地云端扫描，分别选择一张照片和一个视频，每个至多 5 MiB，写入测试临时目录，重复增量导出后离线校验并清理。

```sh
go test -tags live ./internal/source -run '^TestLiveGallery$' -count=1 -v
go test -tags live ./internal/cli -run '^TestLiveGalleryExport$' -count=1 -v
```


## GPS 并发设置

`auth login` 和 `scan` 默认使用 2 路并发读取 GPS。可用环境变量设置默认值，命令行参数优先。取值为 1 到 12 的整数，1 使用逐文件模式。设置在启动命令时生效。中断后可从 SQLite 里记录的进度续扫。

```sh
export HUAWEIPHOTOS_GPS_WORKERS=2
cloudphotos huawei auth login
cloudphotos huawei scan --gps-only --gps-workers 2
```
