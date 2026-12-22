---
name: cloudphotos
description: 通过 cloudphotos 查询小米云相册、百度网盘相机相册、OPPO 云相册、华为云图库、Apple 照片和 iCloud 照片。适用于按地点、日期、相册查找照片和视频，用缩略图选片、查看大图、下载原件、导出和校验备份，以及华为扫码登录、元数据读取和本地索引查询。仅在用户要操作或查询图库时使用。
---

# 云相册

## 命令执行铁律（适用于所有厂商与所有命令）

- **严禁串联执行任何命令**：所有命令（包括 `apple`、`baidu`、`huawei`、`oppo`、`xiaomi`、顶层 `query`、构建命令及辅助检查命令）一律禁止使用管道符 `|`、`&&`、`||`、`;`、命令替换或单次多行脚本串起来执行；也禁止把 `cloudphotos` 输出通过管道传给 `jq`、`grep`、`head`、`xargs` 等工具，否则会遮蔽非零退出码与标准错误输出，出错后无法定位和调试。
- **必须逐条独立执行，确认 OK 后才可执行下一条**：每次终端调用只允许运行**一条**命令。必须等当前命令执行结束，核对退出码为 `0` 且输出内容正常（检查 stderr 刷新告警、JSON 中的 `failed`、`missing` 和每项 `error`）确认 OK 后，才能执行下一条命令。任一步骤报错或退出码非零时立即停在该步排查，不得继续执行后续命令。
- **直接调用可执行路径，不为串联设置临时变量**：优先直接运行 PATH 中的 `cloudphotos`；未加入 PATH 时直接把 `"${CODEX_HOME:-$HOME/.codex}/skills/cloudphotos/scripts/run"` 作为单条命令的程序路径调用，禁止写成 `CP=... && "$CP" ...` 串联。以下示例以 `cloudphotos` 表示该可执行程序。

## 图库与登录规范

按用户指定的厂商和上下文选择 `apple`、`baidu`、`huawei`、`oppo` 或 `xiaomi`，每次仅单独运行需要确认的那一个图库命令（例如只查某一家时只执行对应那一条）：

```sh
cloudphotos apple list --json
```

- 多端都查时按厂商逐条分开执行（每条确认 OK 后再查下一家），结果保留厂商与 ID，分目录导出。不要假定同名文件属于同一张照片。
- 脚本优先用 `CLOUDPHOTOS_BIN`，再用仓库根目录的二进制和 PATH。缺少程序且有源码时，先在仓库根目录单独运行 `go build -o cloudphotos ./cmd/cloudphotos`，确认构建成功后再执行查询命令。
- 所有厂商永久只读。查询自动检查来源更新，位置仅取自来源，缺失时保留为空。不要向外部服务发送私人图片、定位、授权信息或下载链接。
- 云账号使用 `--profile` 选择本地配置。省略时使用 `default`，实际账号由该配置的登录会话决定。登录、查询、预览和导出全程保持 `--profile`、`--config-dir` 一致。
- 小米单独运行 `cloudphotos xiaomi auth login`。让用户用小米手机扫描终端二维码并确认，登录后自动建立索引。不要转发二维码或会话。
- 百度仅支持网盘根目录下 `来自: 设备名/DCIM/Camera` 的相机相册，支持全角冒号。需要登录时单独运行 `cloudphotos baidu auth login`，让用户用百度网盘 App 扫描终端中的官网二维码。仅在需要网页验证时使用 `--browser`。不要将二维码或会话复制到对话或日志。
- Apple 在 macOS 上需要为运行终端开启「系统设置 → 隐私与安全性」中的**完全磁盘访问权限**（读 `Photos.sqlite` 与本地文件，否则报 `operation not permitted`）和**照片**权限（PhotoKit 预览与 iCloud 原件补取，否则报 `Photos access denied`），读取选中项或联动「照片」应用还需开启**自动化 → 照片**。**开启权限后必须完全退出并新开终端再执行命令**，否则旧终端会话或未授权宿主进程仍会访问失败。详见 [Apple 权限与预检](references/apple.md)。
- 华为登录、扫描、地点反查、离线导入、续传和查重见 [华为操作](references/huawei.md)。已有索引时直接查，不要主动扫码或重复扫描。
- OPPO 先查已有索引。首次使用在 macOS 或 Linux 单独执行 `cloudphotos oppo auth login`，用 OPPO 手机扫描本机终端最新的二维码并确认，再在同一 Chrome 窗口完成相册授权。不要把二维码发到聊天或日志。仅手动登录时使用 `auth login --browser`。登录后关闭 Chrome 并自动扫描，后续用 `scan` 刷新。会话检查、扫描、预览和下载均由 Go 直接完成。保护本地 `session.json`，不要输出内容。只读网页当前数据源，优先使用列表坐标。不要索要密码、验证码或 Cookie。
- 百度、华为、OPPO 和小米的云端索引都支持照片 EXIF。用 `query --only-photos --details --json` 查看相机、镜头和地址，`info --json` 查看 `metadata_pending`。元数据读取成功后，缺失字段留空，不再补扫。
- 各家图库独立。单查如 `cloudphotos oppo query --address 合肥 --only-photos --json`（替换为目标厂商）。多家并查单独运行 `cloudphotos query --providers huawei,oppo --address 合肥 --count --json`，结果按厂商分组。Apple 使用系统地点索引，百度、华为、OPPO 和小米共用 `~/.cloudphotos/addresses.sqlite` 地名库。

## 查询和选片（逐条执行，每步确认 OK 后再进下一步）

将下方 `<厂商>` 替换为实际目标（`apple`、`baidu`、`huawei`、`oppo` 或 `xiaomi`），按实际需求逐步单条执行：

1. 查看图库统计与待处理元数据状态，确认输出正常：

```sh
cloudphotos <厂商> info --json
```

2. 先统计匹配总量（不加 `--limit`），确认退出码与 `count`：

```sh
cloudphotos <厂商> query --place 合肥 --only-photos --count --json
```

3. 拉取当前页元数据列表，读取 `items[].id/name/type`：

```sh
cloudphotos <厂商> query --place 合肥 --from 2025-01-01 --before 2026-01-01 --limit 12 --json
```

4. 需要看画面选片时，单独拉取一页缩略图，核对 `failed` 及每项 `error` 后打开成功的 `items[].path`：

```sh
cloudphotos <厂商> thumb --place 合肥 --only-photos --limit 12 --offset 0 --json
```

5. 选定具体 `ID` 后，再单独请求大图核对细节：

```sh
cloudphotos <厂商> thumb --large --id "$ID" --json
```

- 仅需统计或元数据时停在 `query`。相册用 `--album`，日期下界包含当天，`--before` 不含当天。地名受索引完整性影响，必要时单独查 `places --json` 或使用其他语言的地名。
- `thumb`（别名 `some` 和 `thumbnail`）默认 12 项，最多 100 项。只读缓存加 `--local-only`。有部分失败时仍处理成功项。按 `offset + count` 翻页，每次单跑一页，达到 `total` 或没有新项时停止。视频预览只代表封面。
- Apple 多库时加 `--library "$LIB"`。优先直接读取图库已有 JPEG，勿改动返回的文件。缺图时查独立缓存，再通过 PhotoKit 请求显示图并缓存为 PNG。流量由系统决定。百度、华为、OPPO 和小米预览直接获取服务端图片。预览不能当原件。
- 如果 macOS 拒绝访问，区分当前进程与已授权终端。开启权限后必须完全退出并新开已授权终端，再单独运行 `cloudphotos apple preflight --photokit`，分别检查数据库、当前图库与 PhotoKit。不要在旧终端会话或无权限进程中反复重试触发授权，也不要默认为空图库。

## 下载与验证（逐条执行，每步确认 OK 后再进下一步）

仅按用户要求导出。先核对 `ID`、目标路径与筛选范围，严禁把预演、导出、校验拼成一条命令：

1. 大批量或路径待确认时，先单独跑 `--dry-run` 预演，核对计划数量无误：

```sh
cloudphotos <厂商> export "$DEST" --id "$ID" --original-only --dry-run --json
```

2. 预演确认 OK 后，按目标厂商**选对应的一条**单独执行正式导出（`apple` 按需加 `--download-missing --exportdb`；`baidu`、`huawei`、`oppo`、`xiaomi` 使用 `cloudphotos <厂商> export "$DEST" --id "$ID" --original-only --json`）：

```sh
cloudphotos apple export "$DEST" --id "$ID" --original-only --download-missing --exportdb --json
```

3. 导出命令返回并确认 `summary` 的 `written`、`skipped`、`failed`（及 Apple 的 `missing`）符合预期后，再单独执行校验：

```sh
cloudphotos <厂商> verify "$DEST" --json
```

`--original-only` 仅导出主原件。要备份实况视频、RAW 附件和编辑版时去掉该参数。Apple 的 `--download-missing` 在 macOS 上用 PhotoKit 补取原件，`--exportdb` 建立校验清单。百度、华为、OPPO 和小米云端导出自动请求原件并登记清单。不要把缺失项当作成功，不自动转码。
