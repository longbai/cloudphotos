---
name: huaweiphotos
description: 使用 huaweiphotos 命令行管理华为云图库和本地照片索引。适用于华为账号扫码登录、续扫 GPS、按日期地点或相册找照片和视频、缩略图选片与大图复核、查重、整理本地元数据、跨库比较、导出原件与校验备份。仅在用户要操作图库时使用。
---

# 华为云图库

执行用户要求的图库操作，用中文简要报告实际结果。通过本技能目录下的 `scripts/hp` 调用纯 Go CLI，无需浏览器。以下示例用 `"$HP"` 表示脚本绝对路径。安装在默认位置时，每次新建 shell 可先执行：

```sh
HP="${CODEX_HOME:-$HOME/.codex}/skills/huaweiphotos/scripts/hp"
"$HP" info --json
```

脚本优先使用 `HUAWEIPHOTOS_BIN`，其次是本技能所在仓库的可执行文件，最后查找 PATH。缺少二进制且有项目源码时在仓库的 `huaweiphotos/` 子目录执行 `go build -o huaweiphotos ./cmd/huaweiphotos`。版本差异用对应子命令的 `--help` 核实。

## 先确定请求需要什么

- 查询、统计、查重、编辑预览、备份预演和校验可离线执行。已有索引时直接使用，无需登录或扫描。用户指定的 `--profile` 和 `--config-dir` 要在整个流程中保持一致。默认 Profile 是 default。多库不明确时查看 `list --json`。
- 查看 `info --json` 的 assets、photos、videos、located、addressed、gps_pending 和 last_scan。located 是有坐标的数量，addressed 是带地点名的数量。不要把索引完成、GPS 检查完成和原件备份完成混为一谈。
- “继续下载”先核对上下文、现有进程和进度。GPS 补扫用 `scan --gps-only`，备份续传要用原目标、原筛选和原模板执行 `export --update`。不要重复启动正在运行的任务。缺少目标或无法区分时再询问。
- 用户要求登录、刷新或续扫时，按[登录和进度](#登录和进度)执行。云端刷新和下载都依赖会话，离线目录和 ZIP 不需要账号。

## 查找与选片

```sh
"$HP" albums --size --json
"$HP" places --json
"$HP" query --only-photos --place 杭州 --from 2025-01-01 --before 2026-01-01 --count
"$HP" query --near 30.259,120.139 --radius-km 2 --newest-first --limit 10 --json
"$HP" query --only-movies --ext mp4 --min-size 100MB --count
"$HP" query --duplicate --details --json
"$HP" inspect "$ID" --json
```

- 同类可重复条件取并集，不同条件取交集。同名相册用 `--album-id`。纯日期 `--to-date` 包含当天，`--before` 和带时间的上界不包含边界。时间可能来自云端创建时间。
- 普通 `query --json` 读 items 和 count。先用不带 limit 的 `--count` 统计总量，再限制展示。多组件项目可能对应多个文件。查询重复项返回组内所有成员，不能将成员数当成可删除数量。
- 国家或城市用 `query --address 泰国 --only-photos --count`，精确匹配中英文索引。找附近照片用 `query --address Bangkok --radius-km 10`，重名时用 `address lookup` 查看候选，再选 `--near 纬度,经度`。城市按最近居民点估算，中文缺失时试英文。不要把城市中心半径当作行政区。
- 已有 GPS 可通过 `address init [本地ZIP或CSV]` 回填。无库且无本地包会下载 GeoNames。多个图库可用同一个 `GPS2CITY_DB`。导入 `address import FILE` 后，其他图库用 `address refresh` 更新，不必重新扫码。
- `--place` 匹配已存地点名。中国行政区通常到区县。地点名无结果时检查 `--location --no-place` 和 gps_pending，避免误报没有拍摄记录。不要把私人坐标发送到外部地图服务。
- `info --capabilities` 检查人物、关键词、标签等字段。依赖已存数据，不声称能自动识别人脸。只在需要时展示具体文件名、ID 和精确位置。
- 可复用 `--favorite`、`--regex`、`--match-template`、`--from-time`、`--to-time`、`--id`。大批选择可用 `uuid` 每行一个 ID，配合 `--uuid-from-file` 或 `--skip-uuid-from-file`。复用清单前确认来源命令成功。

### 按画面选片

只查数量或元数据时停在本地查询。需要看画面时，先用 `some`（即 `thumb`）按相同条件取一页缩略图。无需提前运行登录或会话验证。示例中的 `ID` 取自第一步选中的记录。

```sh
"$HP" some --address Chumphon --only-photos --newest-first --limit 12 --offset 0 --json
"$HP" thumb --large --id "$ID" --json
```

用本地看图工具打开成功项的 `items[].path`，按画面选出候选，再按 `items[].id` 取大图复核，可重复传入 `--id`。视频只看得到封面。按 `offset + count` 翻页，达到 `total` 或没有新项时停止。检查 `failed` 和逐项 `error`，说明未能查看的范围。不要按文件名猜测内容，也不要将私人图片上传到第三方。两档预览都不能用于原件备份。仅在用户要求原件时按选中 ID 使用 `export`。

## 登录和进度

- 整页预览已缓存时离线读取。云端命令会先复用会话。仅需诊断时用 `auth status --verify --json`。缺少会话或复核确认失效时，在用户看得到的终端执行 `auth login --skip-scan`，成功后重试原命令。仅在用户要求强制换码时加 `--qr`，提示用华为手机「设置 → 华为账号 → 扫一扫」并确认。不要让用户粘贴 Cookie，也不要复制二维码、会话或签名链接到聊天或日志。
- 登录默认同步清单并补 GPS。仅登录或恢复已有任务用 `auth login --skip-scan`。只刷新清单用 `scan --skip-gps`。GPS 默认 2 路，遵守用户指定的并发数。避免无意触发耗时的全量读取或 `scan --digest`。
- macOS 上后台命令输出对用户不可见时，用下面的方式在独立 Terminal 窗口操作。示例仅适用于用户要求默认 Profile 登录后续扫 GPS。选片时去掉后面的 scan 命令。其他任务替换为对应命令，命令中的路径和用户参数需逐个安全引用。

```sh
osascript - "$HP" <<'APPLESCRIPT'
on run argv
    set hpPath to quoted form of (item 1 of argv)
    tell application "Terminal"
        activate
        set sessionTab to do script (hpPath & " auth login --skip-scan && " & hpPath & " scan --gps-only --gps-workers 2")
        set number of rows of front window to 44
        return tty of sessionTab
    end tell
end run
APPLESCRIPT
```

窗口打开仅表示已启动。核对登录结果、进程和两次 `info --json` 的 gps_pending 变化后报告进度。单次 401 或退出码 3 不足以判定会话过期。超时、限流或服务端故障时保留会话，不发起扫码。二维码自动刷新，不连续发起多个登录。退出码 2 检查参数与来源能力，4 表示部分失败，5 表示校验发现差异。

## 导出原件与检查备份

沿用用户指定的目标和筛选。没有目标时先确认保存位置。先预演检查数量、容量和路径，再按用户已授权的范围执行。以下示例以用户选定相册为例：

```sh
"$HP" export "$DEST" --album-id "$ALBUM_ID" --require-original --update --dry-run
"$HP" export "$DEST" --album-id "$ALBUM_ID" --require-original --update
"$HP" exportdb "$DEST" --json
"$HP" verify "$DEST" --json
```

- `--update`、`--only-new`、`--update-errors` 互斥。按日期归档用 `--export-by-date`，自定义文件名保留 `.{ext}`。需要旁车时添加 `--sidecar json` 或 `--sidecar xmp`，其中可能含 GPS。预演报告用 `--report -`。
- 导出结果区分 written、skipped、failed。verify 仅核验清单内已提交的文件，不能证明整库已导出。orphans 只列出未登记文件，不据此删除。不要自动上传或对外分享照片。

## 本地整理与跨库

```sh
"$HP" edit --favorite --add-album 精选 --add-keyword 收藏
"$HP" timewarp --id "$ID" --shift=-1h
"$HP" add-locations --window 5m --no-location --details --limit 10
"$HP" --profile archive import "$SOURCE" --digest
"$HP" compare default archive --json
"$HP" --profile archive sync default
```

- edit、timewarp、add-locations、sync 默认预览。无筛选时作用于全部在库项目。确认选中数量与用户的修改请求一致后，用相同条件加 `--apply` 落库，随后查询验证。只要求查看或建议时不应用。修改保存在本地 SQLite，不写回云端或原件。import 直接建立离线索引，使用独立 Profile。
- limit 在筛选后、推算前生效。统计全库候选数时去掉 limit 和 details。补定位依据最近拍摄时间估算，明确标为推算。用 `--inferred-gps` 查看，`edit --inferred-gps --reset-gps` 预览撤回。普通 `--reset` 会清除选中项全部本地编辑。
- compare 按主文件摘要比较。sync 的位置参数是来源，`--profile` 是目标，只复制唯一摘要匹配的元数据。区分元数据同步与下载原件。
