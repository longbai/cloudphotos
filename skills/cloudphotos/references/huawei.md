# 华为索引、登录和备份

严格遵守主技能的命令执行铁律：**所有命令禁止用管道符 `|`、`&&`、`;` 或多行脚本串联执行；每次只运行一条命令，确认退出码与输出 OK 后才能执行下一条。** 以下示例以 `cloudphotos` 表示可执行程序（未在 PATH 时直接调用 `"${CODEX_HOME:-$HOME/.codex}/skills/cloudphotos/scripts/run"`）。

## 先确定请求需要什么

- 读取前自动核对来源变化。刷新失败时注意提示和索引时效。用户指定的 `--profile` 和 `--config-dir` 要在整个流程中保持一致。默认 Profile 是 `default`，数据目录为 `~/.cloudphotos/huawei/`，缩略图在 `thumbnail/`，大图预览在 `cache/large/`。多库不明确时单独运行 `cloudphotos huawei list --json`。
- 单独查看 `cloudphotos huawei info --json` 的 `assets`、`photos`、`videos`、`located`、`addressed`、`metadata_pending` 和 `last_scan`。`located` 是有坐标的数量，`addressed` 是带地点名的数量。不要把索引完成、元数据读取完成和原件备份完成混为一谈。
- “继续下载”先核对上下文、现有进程和进度。备份续传要用原目标、原筛选和原模板单独执行 `export --update`。不要重复启动正在运行的任务。缺少目标或无法区分时再询问。
- 用户要求登录、刷新或续扫时，按[登录和进度](#登录和进度)执行。云端刷新和下载都依赖会话，离线目录和 ZIP 不需要账号。

## 查找与选片

按查询目标每次单独执行其中所需的一条命令，确认结果 OK 后再决定下一步（切勿多条一起执行或接管道）：

- 查看相册与数量：`cloudphotos huawei albums --size --json`
- 查看已存地点统计：`cloudphotos huawei places --json`
- 按地点与日期统计照片总数：`cloudphotos huawei query --only-photos --place 杭州 --from 2025-01-01 --before 2026-01-01 --count`
- 按坐标半径查找最近照片：`cloudphotos huawei query --near 30.259,120.139 --radius-km 2 --newest-first --limit 10 --json`
- 按格式和体积统计大视频：`cloudphotos huawei query --only-movies --ext mp4 --min-size 100MB --count`
- 查找重复项明细：`cloudphotos huawei query --duplicate --details --json`
- 查看单条资产详情：`cloudphotos huawei inspect "$ID" --json`

筛选说明：

- 同类可重复条件取并集，不同条件取交集。同名相册用 `--album-id`。纯日期 `--to-date` 包含当天，`--before` 和带时间的上界不包含边界。时间可能来自云端创建时间。
- 普通 `query --json` 读 `items` 和 `count`。先单独运行不带 `--limit` 的 `--count` 统计总量，确认后再运行带 `--limit` 的展示命令。多组件项目可能对应多个文件。查询重复项返回组内所有成员，不能将成员数当成可删除数量。
- 国家或城市用 `query --address 泰国 --only-photos --count`，精确匹配中英文索引。找附近照片用 `query --address Bangkok --radius-km 10`；重名时先单独运行 `address lookup` 查看候选，确认坐标后再单独运行 `--near 纬度,经度`。城市按最近居民点估算，中文缺失时试英文。不要把城市中心半径当作行政区。
- 已有 GPS 可通过 `address init [本地ZIP或CSV]` 回填。无库且无本地包会下载 GeoNames。地名库统一保存在 `~/.cloudphotos/addresses.sqlite`。单独导入 `address import FILE` 确认成功后，其他图库再单独运行 `address refresh` 更新，不必重新扫码。
- `--place` 匹配已存地点名。中国行政区通常到区县。地点名无结果时单独检查 `--location --no-place` 和 `metadata_pending`，避免误报没有拍摄记录。不要把私人坐标发送到外部地图服务。
- `info --capabilities` 检查人物、关键词、标签等字段。依赖已存数据，不声称能自动识别人脸。只在需要时展示具体文件名、ID 和精确位置。
- 可复用 `--favorite`、`--regex`、`--match-template`、`--from-time`、`--to-time`、`--id`。大批选择可先将 `uuid` 输出保存到独立清单文件，确认该命令退出码为 `0` 且文件内容有效后，再在下一条命令中配合 `--uuid-from-file` 或 `--skip-uuid-from-file` 使用（禁止用管道把两条命令串在一起）。

## 登录和进度

- 仅需缓存预览时使用 `--local-only`。云端命令会先复用会话。仅需诊断时单独运行 `cloudphotos huawei auth status --verify --json`。缺少会话或复核确认失效时，在用户可见的当前终端单独执行 `auth login --skip-scan`，确认登录成功后再重试原命令。仅在用户要求强制换码时加 `--qr`，提示用华为手机「设置 → 华为账号 → 扫一扫」并确认。不要让用户粘贴 Cookie，也不要复制二维码、会话或签名链接到聊天或日志。
- 登录默认读取清单和元数据。仅登录用 `auth login --skip-scan`。元数据读取默认 2 路，遵守用户指定的并发数。避免无意触发耗时的全量读取或 `scan --digest`。
- 扫码只使用当前终端，不打开新窗口或标签页。如果后台输出对用户不可见，先给出在当前终端可直接执行的单条登录命令，保留原有 Profile 和配置目录参数。不要在后台启动扫码。
- 读取元数据时，核对进程和先后两次单独执行的 `info --json` 中 `metadata_pending` 变化后报告进度。
- 单次 401 或退出码 3 不足以判定会话过期。超时、限流或服务端故障时保留会话，不发起扫码。二维码自动刷新，不连续发起多个登录。退出码 2 检查参数与来源能力，4 表示部分失败，5 表示校验发现差异。

## 导出原件与检查备份（逐条执行，每步确认 OK 后再进下一步）

沿用用户指定的目标和筛选。没有目标时先确认保存位置。以下以选定相册为例，必须分步逐条执行：

1. 先单独执行预演，检查计划数量、容量和路径，确认无误：

```sh
cloudphotos huawei export "$DEST" --album-id "$ALBUM_ID" --require-original --update --dry-run
```

2. 预演确认 OK 后，单独执行正式导出并核对 `written`、`skipped`、`failed`：

```sh
cloudphotos huawei export "$DEST" --album-id "$ALBUM_ID" --require-original --update
```

3. 需要查看导出清单记录时，单独执行：

```sh
cloudphotos huawei exportdb "$DEST" --json
```

4. 单独执行离线完整性校验并确认退出码为 `0`：

```sh
cloudphotos huawei verify "$DEST" --json
```

- `--update`、`--only-new`、`--update-errors` 互斥。按日期归档用 `--export-by-date`，自定义文件名保留 `.{ext}`。需要旁车时添加 `--sidecar json` 或 `--sidecar xmp`，其中可能含 GPS。预演报告用 `--report -`。
- `verify` 仅核验清单内已提交的文件，不能证明整库已导出。`orphans` 只列出未登记文件，不据此删除。不要自动上传或对外分享照片。

## 离线索引与只读比较（逐条执行）

1. 先单独导入离线目录或 ZIP 并确认索引建立成功：

```sh
cloudphotos huawei --profile archive import "$SOURCE" --digest
```

2. 导入确认 OK 后，再单独运行比较命令：

```sh
cloudphotos huawei compare default archive --json
```
