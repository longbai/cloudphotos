# applephotos

参考 [OSXPhotos](https://github.com/RhetTbull/osxphotos) 的 Go 命令行工具。可查询 Apple Photos 图库、按元数据整理和导出文件、比对图库、校验备份，并在 macOS 上通过「照片」应用导入和编辑项目。

## 快速使用

需要 Go 1.27.5 或更高版本。与其他子项目共用仓库根目录的 `go.mod`。先在仓库根目录运行 `cd apple`，再执行本文命令。

```sh
CGO_ENABLED=0 go build -o applephotos ./cmd/applephotos
./applephotos version
./applephotos list
./applephotos info
./applephotos query --favorite --limit 5 --json
./applephotos export ~/Desktop/PhotosBackup --export-by-date --dry-run
./applephotos help export
```

默认查找 `~/Pictures` 下唯一的 `.photoslibrary`。有多个图库时用 `-l` 或 `--library` 指定图库目录，也可传入 `database/Photos.sqlite`。SQLite 连接只读，可能创建 WAL/SHM 辅助文件。复制活跃图库时请确保数据库与 WAL 一致。macOS 提示 `operation not permitted` 时检查运行终端的系统隐私权限，或改用可访问的完整副本。

**写入范围**　普通查询不会更改照片记录。导出默认只在目标目录新建文件。下文的导入、编辑、同步和文件元数据命令会修改指定目标。示例使用 `--dry-run` 预览，确认目标后去掉该参数才会执行。照片应用中的改动可能经 iCloud 同步至其他设备。

## 平台与依赖

SQLite 使用 `modernc.org/sqlite`。Go 核心与数据库驱动均可在 `CGO_ENABLED=0` 下构建，不用额外安装 SQLite、Python 或 C 编译器。版本 0.3.0 支持构建 macOS、Linux、Windows 的 amd64 和 arm64 可执行文件。运行 `scripts/build.sh` 构建全部目标，或传入 `windows/amd64 linux/arm64` 等目标组合。

| 工作流 | macOS | Windows / Linux |
| --- | --- | --- |
| 查询、统计、搜索、快照、比对、本地导出、校验 | 支持 | 支持 |
| 生成导入计划、离线分析 GPS、同步预览 | 支持 | 支持，需用本地副本 |
| JPEG、PNG、GIF 解码和 JPEG 编码 | Go 标准库 | Go 标准库 |
| HEIC、RAW、视频帧转换 | 依赖 sips 或 FFmpeg | 依赖有对应解码器的 FFmpeg |
| ExifTool 读写 | 需要 ExifTool | 需要 ExifTool |
| 照片应用写入、选中项、PhotoKit、iCloud、Finder | 需要系统授权 | 不可用 |
| install、uninstall、run、repl | 可选 Python 3 | 可选 Python 3 |

将完整的图库包复制到其他平台，保留 database、originals 和 resources 的目录层级。只复制数据库时能查元数据，不能导出不存在的照片。外部引用、未下载的 iCloud 文件也不会随图库包自动复制。Windows 建议使用本地盘符。不同系统对大小写、文件名和符号链接的限制不同。

```powershell
$env:CGO_ENABLED = '0'
go build -o applephotos.exe ./cmd/applephotos
.\applephotos.exe info -l 'D:\Backup\Photos Library.photoslibrary'
.\applephotos.exe export 'D:\Export' -l 'D:\Backup\Photos Library.photoslibrary' --dry-run
```

```sh
./applephotos query --library '/mnt/photos/Photos Library.photoslibrary' --favorite --json
```

## 公开包

命令行入口与参数处理在 `cmd/applephotos`。业务包是可直接导入的 Go 包，没有 internal 目录或额外 SDK 层。

| 包 | 入口 |
| --- | --- |
| `photos` | Resolve、Query、Walk、Filter、Asset、NearestLocations、Snapshot、Grep、CompareBy |
| `exporter` | Run、Options、Processing、Render、Catalog、History、WriteMetadata |
| `importer` | Plan、Execute、Options、Item |
| `mac` | Request、Apply、Bridge |
| `dbfile` | Open、OpenSnapshotSource |

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/longbai/cloudphotos/apple/photos"
)

func main() {
    root, db, err := photos.Resolve(os.Args[1])
    if err != nil { log.Fatal(err) }
    filter := photos.Filter{Favorite: true, Limit: 5}
    err = photos.Walk(root, db, filter, func(a photos.Asset) error {
        fmt.Println(a.UUID, a.Filename, a.Path)
        return nil
    })
    if err != nil { log.Fatal(err) }
}
```

`photos.Query` 返回切片。`Walk` 逐项调用回调，回调返回错误即可停止。重复项检测需要先统计候选文件大小，再对同大小文件计算 SHA-256。高级条件放入 `photos.Filter{Advanced: photos.Advanced{Year: 2025}}`。

## 高级查询与数据库工具

```sh
LIB="$HOME/Pictures/Photos Library.photoslibrary"
./applephotos query --duplicate --json
./applephotos query --year 2024 --from-time 09:00 --to-time 18:00 --not-favorite
./applephotos query --added-in-last 7d --newest-first --not-missing
./applephotos query --regex '(?i)london|paris' --search-info
./applephotos query --exif 'Model=iPhone 6s' --query-eval 'width > 2000 && !movie'
./applephotos query --uuid-from-file ids.txt --json
./applephotos snap before.sqlite -l "$LIB"
./applephotos diff before.sqlite "$LIB" --json
./applephotos compare "$LIB" /Volumes/Backup/Photos.photoslibrary --signature sha256
./applephotos grep -i 'london' -l before.sqlite
./applephotos debug-dump -l "$LIB"
```

- `--deleted` 包含回收站，`--deleted-only` 仅回收站，`--hidden` 仅隐藏项目。`--duplicate` 只返回本地原件内容完全一致的所有组员。
- 支持 `--screenshot`、`--screen-recording`、`--selfie`、`--portrait`、`--panorama`、`--spatial`、`--slow-mo`、`--time-lapse`、`--burst`、`--hdr`、`--has-raw`、`--rating`、`--is-reference`、`--shared-library`、`--shared-moment`、`--cloudasset`、`--incloud` 等筛选。具体以 `--help` 为准。
- 数据库提供时，JSON 还包含 EXIF、归一化人脸坐标、评分、评论和点赞数。搜索索引可提供 OCR 文本、活动及事件。部分旧版本没有相应字段。缺失布尔标志按 false 处理。
- `--query-eval` 使用 Expr 语法和 JSON 字段名。`--query-function PROGRAM` 对每个候选项运行程序，stdin 提供单条 JSON，stdout 须返回 true 或 false。仅使用可信程序。
- 快照是通过 SQLite 生成的独立数据库，不包含媒体或搜索索引。`--signature` 支持 uuid、sha256 和模板，重复标识会报错。按摘要比较要求文件可读。
- 遗留图库支持识别 `database/Library.apdb` 及 `Database/apdb/Library.apdb`，读取 RKVersion、RKMaster 基础信息及本地原件。旧版派生文件和独立人脸库尚未覆盖。

## 导出任务与恢复

```sh
DEST="$HOME/Desktop/PhotosBackup"
./applephotos export "$DEST" --convert-to-jpeg --jpeg-quality 90 --thumbnail --report export.csv --progress
./applephotos export "$DEST" --exportdb --update --retry 2 --retry-wait 3s --continue-on-error
./applephotos exportdb history "$DEST" --json
./applephotos exportdb errors "$DEST"
./applephotos export "$DEST" --update-errors --retry 2
./applephotos export "$DEST" --update --cleanup --dry-run
./applephotos export "$DEST" --favorite --directory '{created.year}' --save-config favorite.json --config-only
./applephotos export "$DEST" --load-config favorite.json --dry-run
```

- `--convert-to-jpeg` 和 `--fix-orientation` 输出重新编码的 JPEG，方向校正依赖图库方向字段。重新编码不自动保留全部嵌入元数据。`--preview` 和 `--thumbnail` 生成长边最多 2048 和 320 像素的副本。`--preview-if-missing` 尝试用编辑文件或已有派生图。`--export-aae` 复制识别到的 AAE 文件，不合成调整记录。
- `--only-new` 遇到已占用名称就跳过。`--force-update` 强制另存新副本。`--touch-file` 设置修改时间。`--export-as-hardlink` 仅适用于同一文件系统且内容无需转换的文件。**硬链接共享原件字节，修改任一链接会同时改变原件。**
- `--report` 新建 CSV，`--progress` 输出逐项进度，`--continue-on-error` 继续处理后汇总错误。`--update-errors` 按 UUID 和资源类型重试清单中的最近失败或缺失项，请复用原导出选项。未启用清单的任务无法补查历史。
- **清理会删除目标文件。** `--cleanup` 以当前筛选结果为准，在无缺失和失败的完整遍历后，只删除已登记、此次不再保留且摘要未变的普通文件。先预览，避免误用筛选条件。不会递归清除未登记文件。
- `--post-command PROGRAM` 将导出路径和 UUID 作为两个参数传给程序。macOS 还支持 `--finder-tag-keywords` 与 `--xattr-template NAME=TEMPLATE`。配置为 JSON 参数数组，可含清理选项或外部程序路径，只加载可信文件。
- `template` 不传模板时进入交互预览，输入 `:q` 退出。可用 `{created.strftime(%Y-%m-%d)}`、`{exif.Model}`、`{title|replace(old,new)}`、`{title|regex(pattern,replacement)}`、`{keyword|filter(startswith A)}`、`{title|truncate(30)}`。

## 批量导入和编辑计划

下面的 ID 应替换为实际目标。

```sh
ID=3DD2C897-F19E-4CA6-8C22-B027D5A71907
./applephotos import ./media --walk --split-folder --skip-dups --auto-live --sidecar auto --dry-run
./applephotos import ./backup --exportdb --resume completed.txt --report import.csv --dry-run
./applephotos add-locations --window 30m --library "$LIB" --dry-run
./applephotos timewarp "$ID" --timezone Asia/Shanghai --library "$LIB" --dry-run
./applephotos batch-edit "$ID" --title '旅行' --save-undo undo.json -l "$LIB" --dry-run
./applephotos batch-edit --undo undo.json --dry-run
./applephotos sync --library "$LIB" --target /path/to/Target.photoslibrary --uuid "$ID" --fields title,keywords --signature sha256 --merge --unmatched
```

- `--walk` 递归发现媒体，`--split-folder` 将目录转为层级相簿。`--skip-dups` 对本批文件计算摘要，`--check-library PATH` 还会检查已有的可读原件。`--sidecar auto` 优先查找 JSON，再尝试 XMP，支持本工具写出的字段。`--parse-date` 和 `--parse-folder-date` 使用 Go 时间布局，例如 `20060102_150405`。
- `--auto-live` 按同目录同名配对 MOV 和照片，`--auto-raw` 配对 RAW 与 JPEG/HEIC。用 `--edited-suffix _edited` 可将同名编辑图、视频或成对 Live Photo 归入原件。配对写入需指定 `-l`，目标必须是当前打开的系统图库。`--exportdb` 校验清单后按图库导出目录和 UUID 关联原件、编辑图、视频、Live Photo、RAW 和 AAE。PhotoKit 会检查资源组合，一次提交创建请求。没有 AAE 时使用渲染结果和自定义调整包。原始编辑历史是否可重用取决于资源和系统版本。
- `--resume FILE` 追加已完成的摘要。如果创建后补写元数据失败，检查点记录待处理 UUID，再次执行时只补元数据。每个目标图库使用独立的可信检查点。进程意外退出仍可能留下未登记的导入。
- `batch-edit`、`timewarp`、`add-locations` 支持 `--selected`、`--album`、`--person`、`--has-keyword`、`--name`、`--year`、日期范围、`--limit` 和 `--query-eval`。选中模式在预览时也会访问「照片」。`add-locations --window 30m` 在全库可见项目中寻找最近的 GPS 来源，只更新匹配且无坐标的目标。不加筛选时处理全部可见项目。
- `batch-edit --template` 逐项渲染标题、描述、关键词和相簿名。`--save-undo` 保存变更前的元数据。写入出错时按逆序尝试恢复，包括时间和位置。清空原来没有的坐标和移除新增相簿成员需要系统图库 PhotoKit 权限。相簿重名会导致恢复失败，新建空相簿会保留。撤销文件仅用于原图库。
- `timewarp` 支持 `--compare-exif`、`--pull-exif`、`--reset`（从原件 EXIF 恢复）、`--push-exif`（原地写入并保留备份）、`--use-file-time`、`--match-time HH:MM:SS`、`--parse-date`（文件名去扩展名，Go 时间布局）、`--function PROGRAM`（标准输入为照片 JSON，返回 RFC3339）。`--timezone` 重新解释当地时间，附加 `--native-timezone` 可同时写入时区字段，要求 macOS 27.3 和对应 SDK 构建的辅助程序。`--date-added RFC3339` 与 `--date-added-from-photo` 依赖未公开的 PhotoKit 接口。
- `sync --target` 校验当前打开的目标图库。`--conflict error|skip|source|target` 默认遇到冲突停止，skip 跳过整项，target 保留已有字段并补空缺。用 `--merge` 合并关键词，`--album-hierarchy` 按目录层级添加相簿成员。交换文件是本工具的版本化 JSON，包含 UUID、文件名及所选元数据。用 `--import` 读取时可缩小字段范围，不支持按原文件摘要匹配。

```sh
./applephotos batch-edit -l "$LIB" --album 旅行 --template --title '{created.strftime(%Y)} {original_filename}' --dry-run
./applephotos sync -l "$LIB" --uuid "$ID" --fields title,keywords,albums --export metadata.json
./applephotos sync --import metadata.json --target "$TARGET" --album-hierarchy --merge --dry-run
```

## 命令行工具

`shell-completion bash|zsh|fish|powershell` 输出命令补全脚本。`theme plain|dark|light` 控制终端帮助颜色。`update --check` 查询可用的 Go 模块，`update --dry-run` 显示计划，实际升级需要可访问的已发布模块、Go 工具链和程序目录写权限。

可选的 `install`、`uninstall`、`run`、`repl` 使用用户配置目录下独立的 Python venv，按需创建，默认不安装上游 Python 包。核心命令不调用该环境。

## 查询与比对

```sh
LIB="$HOME/Pictures/Photos Library.photoslibrary"
./applephotos -l "$LIB" albums
./applephotos keywords -l "$LIB" --json
./applephotos persons -l "$LIB" --album '旅行'
./applephotos query -l "$LIB" --keyword Kids --keyword Family --person Katie --json
./applephotos dump -l "$LIB" --from-date 2024-01-01 --to-date 2024-12-31 > photos.csv
./applephotos query -l "$LIB" --only-movies --min-size 200MB
./applephotos query -l "$LIB" --edited --missing --json
./applephotos labels -l "$LIB"
./applephotos places -l "$LIB"
./applephotos dbversion -l "$LIB"
./applephotos orphans -l "$LIB" --json
./applephotos compare "$LIB" /Volumes/Backup/Photos.photoslibrary --json
```

- `list` 列出图库。`info` 统计筛选结果中的照片、视频、收藏、隐藏及原件缺失数。默认排除隐藏和已删除项目。`albums`、`keywords`、`persons` 按名称汇总，同名合并。
- `query` 默认输出时间、UUID、文件名和原件路径，支持 `--json` 和 `--csv`。`dump` 默认输出 CSV。CSV 多值字段以竖线连接。日期按拍摄时区计算，异常时间回退到导入时间，`date_source` 标为 `added`。两者都不可用时标为 `unknown`。
- `--album`、`--keyword`、`--person`、`--uuid`、`--label`、`--place` 忽略大小写精确匹配。同一选项重复时满足任意值即可，不同条件须同时满足。`--name`、`--title`、`--description` 按子串筛选。
- `--favorite`、`--include-hidden`、`--only-photos`、`--only-movies`、`--edited`、`--live`、`--has-location` 和 `--missing` 控制范围。`--min-size`、`--max-size` 按数据库中的原件大小筛选。
- `--from-date`、`--to-date` 使用 YYYY-MM-DD，包含首尾日期。`--limit N` 限制匹配项目数，0 表示不限。
- `--search-info` 额外加载 `database/search/psi.sqlite` 或 `leo.sqlite`。`labels` 和 `places` 自动读取该索引，无索引时标签为空，地名回退到 GPS 坐标。索引可能尚未生成或不完整。
- `dbversion` 输出图库 UUID、Core Data 元数据版本和资产表名。`compare` 按 UUID 比较可见项目及其元数据，输出 added、removed、changed，不比较原件字节。`orphans` 只列出 originals 中按文件名找不到对应记录的候选项，已考虑隐藏、回收站和配对文件。不要据此自动删除文件。

## 导出与验证

```sh
DEST="$HOME/Desktop/PhotosBackup"
./applephotos export "$DEST" --export-by-date --sidecar json --update --exportdb
./applephotos exportdb list "$DEST" --json
./applephotos exportdb verify "$DEST"
./applephotos template '{created.year}/{place.name.country,Unknown}/{title,{original_name}}' --limit 5
./applephotos export ~/Desktop/Travel --album '旅行' \
  --directory '{created.year}/{created.mm}' --filename '{original_name}-{uuid}' --sidecar xmp
```

默认导出本地原件、编辑版、Live Photo 配对视频和已识别的 RAW 伴随文件。编辑版默认追加 `_edited`。同名依次追加 `_1`、`_2`。禁止向源图库内导出。stdout 输出路径，stderr 输出缺失资源和统计。缺失项目会跳过，读写错误会中止。仅有数据库副本、外部引用或 iCloud 未下载原件时，请检查 `missing` 数量。

| 参数 | 行为 |
| --- | --- |
| `--skip-original`、`--skip-edited`、`--skip-live`、`--skip-raw` | 排除相应资源 |
| `--skip-original-if-edited` | 照片有调整记录时跳过原件，即使编辑文件缺失 |
| `--edited-suffix _EDIT` | 自定义编辑版后缀 |
| `--export-by-date` | 以年/月/日建目录，与 `--directory` 互斥 |
| `--sidecar json` 或 `--sidecar xmp` | 输出如 IMG.jpg.json 或 IMG.jpg.xmp。JSON 可能包含路径、位置及姓名 |
| `--update` | 按大小和 SHA-256 比对内容，同时核对所选旁车文件。完全相同则跳过，内容变化则另存 |
| `--exportdb` | 在目标目录建立 .applephotos-export.sqlite，登记导出文件和旁车的摘要 |
| `--download-missing` | 通过 macOS PhotoKit 把可用的缺失资源下载到临时目录再导出 |
| `--exiftool` | 在临时副本中写入 XMP 标题、描述、关键词和日期，再导出 |

`exportdb verify` 逐项重算摘要，文件丢失或变化时退出码非零。清单只覆盖启用了 `--exportdb` 的导出。预览不会下载文件、调用 ExifTool 或创建目标目录，因此远端格式和内容相关的重名处理可能与实际导出不同。

### 模板

`--filename` 自动保留扩展名。`--directory` 使用相对路径。支持以下字段和常用组合。

- 文件与元数据包括 `{original_name}`、`{original_filename}`、`{ext}`、`{uuid}`、`{title}`、`{description}`、`{favorite}`、`{edited}`、`{live}`、`{resource}`。
- 时间包括 `{created.date}`、`{created.year}`、`{created.month}`（英文月份）、`{created.mm}`、`{created.dd}`、`{created.hour}`、`{created.minute}`、`{created.second}`。
- 集合包括 `{folder_album}`、`{album}`、`{keyword}`、`{person}`、`{label}`。整个目录模板只含其中一个字段时，每个值各导出一份，空集合使用 _unknown。`{folder_album}` 保留相簿层级。其他位置插入逗号连接的文本。
- 支持地点 `{place}`、`{place.name.country}`，大小写与去空格过滤器 `|lower`、`|upper`、`|strip`，嵌套默认值 `{title,{original_name}}` 和条件 `{favorite?#,}`。

## macOS 系统集成

先运行 `preflight` 分别检查数据库可读性（`database_readable`）和自动化访问的当前图库（`active`）。任一检查失败仍会打印 JSON，并以非零状态退出。加 `--photokit` 时同时验证照片权限与系统图库（`photokit_ready`）。若提示 `Photos access denied`，在 macOS「隐私与安全性 → 照片」检查运行应用的授权。若数据库仍报 `operation not permitted`，可改用可读的独立图库副本。传入目标图库时，工具通过 lsof 比对「照片」进程打开的数据库文件，无法确认时停止。PhotoKit 通过运行时读取图库 URL 进行核对，相关接口可能随系统变化。未指定目标的普通编辑直接操作当前图库，切勿在任务运行中切换图库。

`smart-albums`、`shared-albums` 默认使用系统图库。显式使用 `--active-library -l "$LIB"` 可尝试打开当前非系统图库读取相簿，依赖未公开接口，不请求升级。按相簿筛选时，成员 UUID 与本地查询结果取交集。

`--download-missing` 查询 PhotoKit 云端资源，按需下载原件、编辑版、RAW 和 Live 视频，配合 `--export-aae` 下载调整数据。预览不会联系 iCloud。`--use-photos-export` 通过「照片」导出缺失资源，与前者合用时作为回退，无法单独恢复 AAE。`--reference-root DIR` 允许从该目录下读取通过文件系统书签或 Alias 定位的原件，只用于可信图库。

```sh
./applephotos preflight -l "$LIB" --photokit
./applephotos smart-albums --json
./applephotos shared-albums --uuid
./applephotos query --smart-album '个人收藏' --json
./applephotos export "$DEST" -l "$LIB" --download-missing --use-photos-export --export-aae --dry-run
./applephotos uuid
./applephotos inspect -l "$LIB" --watch --interval 2s
./applephotos inspect -l "$LIB" --interactive
./applephotos show --album '旅行/上海'
./applephotos show --folder '旅行'
```

`inspect --interactive` 支持 n 下一张、p 上一张、r 重读选择、s 在「照片」定位、q 退出。

普通 Go 构建首次使用 PhotoKit 时通过 swiftc 编译临时辅助程序。运行 `scripts/package-macos.sh arm64` 或 `scripts/package-macos.sh amd64` 可生成包含预编译辅助程序的 ZIP，使用时两份可执行文件须放在一起。Go 程序会验证辅助程序 SHA-256。默认使用本地临时签名，发布者可设置 `SIGN_IDENTITY` 使用 Developer ID，另外设置 `NOTARY_PROFILE` 才会将 ZIP 提交 Apple 公证。

导入和回写通过 macOS 自动化接口操作「照片」应用当前打开的图库，可能需要授予自动化权限。`uuid` 打印选中项目 ID，`inspect` 查询对应记录，`show UUID` 在应用中定位。下面的 ID 应替换为实际目标。

```sh
ID=3DD2C897-F19E-4CA6-8C22-B027D5A71907
./applephotos import ~/Desktop/photo.jpg --add-to-album '旅行' --dry-run
./applephotos batch-edit --uuid "$ID" --title '日落' --keyword 海边 --favorite --dry-run
./applephotos add-locations "$ID" --location 31.2304,121.4737 --dry-run
./applephotos timewarp "$ID" --shift=-1h30m --dry-run
./applephotos sync --library /Volumes/Backup/Photos.photoslibrary \
  --uuid "$ID" --fields title,description,keywords,albums --dry-run
```

`batch-edit` 可重复传入 UUID。`--keyword` 会替换关键词列表，`--favorite=false` 取消收藏，`--date` 接受 RFC3339。`sync` 从指定源图库读取同 UUID 项目，只同步明确选择的字段。可选字段为 title、description、keywords、albums、favorite、date、location。相簿按名称添加，不移除既有成员关系。跨接口批量调用不具备原子性，若中途报错应先检查已生效的项目。

## 直接写入文件

可选 `--gps`、`--faces`、`--rating` 将坐标、具名人脸区域和评分写入 XMP。默认不写这些敏感信息。`--dates-only` 只写时间和偏移量。这些命令需要 PATH 中可用的 ExifTool。不同于导出时的 `--exiftool`，以下命令会原地修改文件并保留后缀为 `_original` 的备份，已有备份时拒绝覆盖。**push-exif 会改变图库内的原件字节**，可能使图库内元数据与文件不一致。优先在独立图库副本上使用。修改已登记的导出文件后，原校验清单会报告 changed。

```sh
./applephotos exiftool /path/to/IMG.jpg --dry-run
./applephotos push-exif --library /path/to/Copy.photoslibrary --uuid "$ID" --dry-run
```

`exiftool` 读取显式文件旁的 .json 元数据，忽略其中记录的文件路径。`push-exif` 只接受明确指定的 UUID。均写入 XMP 标题、描述、关键词和有效时间。

## 测试与兼容范围

```sh
go vet ./...
go test -race -cover ./...
OSXPHOTOS_TESTS=/absolute/path/to/osxphotos/tests go test ./cmd/applephotos -run TestUpstream -v
```

核心使用纯 Go 和 SQLite。`testlib` 生成隔离图库。GitHub Actions 配置了 macOS、Windows 和 Linux 测试。上游回归测试默认跳过，启用后会读取 10.15.7、12.0.1、13.0.0 和 15.4.1 公开样本。

已核对四个版本的图库读取、上游样本的编辑版导出及 ExifTool 写入。macOS 自动化写入使用模拟应用测试，PhotoKit 做无权限请求的编译与启动检查。Finder 标签、扩展属性和文件书签在 macOS 临时文件中做写入与读回测试。用 `go test -run "^$" -bench BenchmarkLookupUUID ./photos` 可对 1 万条合成记录执行 UUID 查询基准测试。未用个人图库实测 iCloud 下载或真实回写。Apple 私有表结构和应用接口可能随版本变化。

本项目独立实现常用工作流。命令参数、导出数据库与 JSON 格式不保证和上游兼容。上游专用 Python 对象、模板语法、旧版图库、特殊媒体及所有参数组合尚未逐项实现等价兼容。
