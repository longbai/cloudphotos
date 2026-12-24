# cloudphotos

**一个给 AI Agent 用的云相册 Skill。** 直接告诉 Agent 你想找哪天、几点、在哪里拍的照片或视频。它可以帮你从 iCloud 照片、华为云相册、小米云相册、OPPO 云相册和百度网盘相机备份中选片，整理成本地相册，再把相册做成视频。

> 帮我找出去年国庆假期在杭州拍的照片，从 iCloud 照片和华为云相册各挑 5 张，按时间排好，做一本能在电脑上打开的相册。

[安装 Skill](#安装-skill) · [连接图库](#连接图库) · [试试这些说法](#试试这些说法) · [查看 Skill 源码](skills/cloudphotos/)

## 安装 Skill

**只装一次 Skill 就可以开始。** 在 Codex、Claude、WorkBuddy 或 Antigravity（反重力）等支持加载 Skill 和运行本地命令的 Agent 中，发送下面这段话。

> 请从 https://github.com/longbai/cloudphotos 安装 `skills/cloudphotos` 整个目录，保留里面的启动脚本。安装后帮我检查能否运行，先不要访问我的照片。

如果使用 GitHub 导入界面，仓库填 `longbai/cloudphotos`，目录填 [`skills/cloudphotos`](skills/cloudphotos/)。只导入单个 `SKILL.md` 会缺少自动安装脚本。

首次运行时，Skill 会优先复用已有的 cloudphotos 程序。如果电脑上没有，Skill 会自动识别系统和处理器，从 [GitHub Releases](https://github.com/longbai/cloudphotos/releases/latest) 下载对应版本，校验后安装到当前用户目录。你无需手动下载 CLI、安装 Go 或配置环境变量。如果 Agent 请求下载或运行权限，核对来源后按提示确认即可。

## 连接图库

告诉 Agent 你要用哪个图库。只需连接想用的平台，已有的登录会话会自动复用。

> 帮我连接华为云相册。登录成功后，先告诉我有多少张照片和多少段视频。

| 图库 | 首次使用时你需要做什么 |
| --- | --- |
| iCloud 照片 | 选择一种方式即可。[网页访问](apple/README.md)需开启「通过网页访问 iCloud 数据」并完成双重认证，中国大陆账号请提前告诉 Agent。使用 [macOS PhotoKit](apple2/README.md) 时，在 Mac 上开启 iCloud 照片同步，并授权 Agent 访问照片 |
| [百度网盘相机备份](baidu/README.md) | 用百度网盘 App 扫码。支持网盘根目录下各设备备份的 `DCIM/Camera` 相机相册 |
| [华为云相册](huawei/README.md) | 用华为手机扫描登录二维码并确认 |
| [OPPO 云相册](oppo/README.md) | 在 macOS 或 Linux 上用 OPPO 手机扫码，再到弹出的 Chrome 窗口完成相册授权 |
| [小米云相册](xiaomi/README.md) | 用小米手机扫描登录二维码并确认 |

密码和验证码只在本机登录界面或终端输入。请勿把验证码、登录二维码或会话文件发到聊天里。

## 试试这些说法

可以把下面三句话依次发给 Agent，先看候选照片，再决定要不要导出原件。

**1. 按时间和地点找照片**

> 在华为云相册里找出 2025 年 5 月在北京拍的照片，只看每天傍晚 6 点到 8 点的。先给我看缩略图。

**2. 选片并生成相册**

> 从刚才的照片里选 12 张，尽量避开相似的画面。按拍摄时间排列，把原件和一个能用浏览器打开的相册放到桌面的「北京傍晚」文件夹。

**3. 从相册生成视频**

> 用「北京傍晚」里的照片做一个横屏视频，沿用相册顺序，每张显示 3 秒，保存为 MP4，完成后告诉我文件在哪里。

Skill 负责搜索、预览和导出。Agent 用导出的文件制作本地相册，生成视频时还需要 FFmpeg 等本地视频工具。如果已经有相册，可以直接从第 3 步开始，告诉 Agent 相册名称或本地路径。

### 还可以这样问

| 任务 | 发给 Agent 的话 |
| --- | --- |
| 跨图库统计 | 去年我在上海拍了多少张照片？分别统计 iCloud 照片、小米云相册和 OPPO 云相册，只告诉我数量。 |
| 查找视频 | 在百度网盘相机备份里找出 2025 年春节期间拍的视频，按拍摄日期列出来。 |
| 导出原件 | 把华为云相册里「毕业旅行」相册的照片原件导出到本地，完成后检查有没有遗漏。 |
| 验证备份 | 离线检查上次导出的备份，告诉我哪些文件缺失或损坏。 |

## 我的照片会被修改吗？

**原图库始终只读。** cloudphotos 不会删除照片、修改拍摄信息或在云端新建相册。生成的相册、视频和导出副本保存在本地。登录信息、图库索引和预览缓存按平台和账号配置分开保存。

- **按地点搜索**依赖图库或原件记录的位置。没有定位信息的照片可能搜不到，可以先按日期找。程序不会根据相邻照片猜测位置。
- **查询前会自动检查更新**，首次整理大型图库可能需要一些时间。刷新失败时，Agent 可能只能看到上次保存的结果。账号不匹配时会停止操作。

## 技术参考

日常使用直接和 Agent 对话即可。下面的内容供手动运行命令或集成 Skill 时查阅。

<details>
<summary>Skill 集成、自动安装与源码构建</summary>

[Skill 入口](skills/cloudphotos/SKILL.md) 和 [启动脚本](skills/cloudphotos/scripts/) 一起分发。启动脚本依次检查 `CLOUDPHOTOS_BIN`、`PATH` 和 `~/.cloudphotos/bin/<系统>-<架构>/`。自动下载时用同一发布版的 `SHA256SUMS` 校验文件。macOS 版同时安装 PhotoKit 辅助程序。需要独立运行 CLI 时，可从 [Releases](https://github.com/longbai/cloudphotos/releases/latest) 下载。

在仓库根目录测试 Skill 启动脚本时，macOS 和 Linux 使用 `sh skills/cloudphotos/scripts/run.sh version`，Windows PowerShell 使用 `.\skills\cloudphotos\scripts\run.ps1 version`。

### 从源码构建与验证

开发时使用 Go 1.27.5 或更高版本，在仓库根目录执行。

```sh
CGO_ENABLED=0 go build -o cloudphotos ./cmd/cloudphotos
./cloudphotos --help
go test ./...
go vet ./...
scripts/build.sh
scripts/package-macos.sh arm64
scripts/package-macos.sh amd64
```

发行文件位于 `dist/`。查看补全脚本可运行 `cloudphotos completion zsh`。

</details>

<details>
<summary>时间、地点和跨图库查询</summary>

```sh
cloudphotos huawei query --from 2025-05-01 --before 2025-06-01 --place 北京 --only-photos --json
```

| 搜索条件 | 参数示例 | 含义 |
| --- | --- | --- |
| 日期 | `--from 2025-05-01 --before 2025-06-01` | 包含 5 月 1 日，不含 6 月 1 日 |
| 每天的拍摄时段 | `--from-time 18:00 --to-time 20:00` | 按记录的本地拍摄时间筛选，含起点、不含终点 |
| 地点 | `--place 北京` 或 `--address 北京` | 前者匹配地名子串，后者精确匹配地点或国家 |

时间和地点可以单独使用，也可以组合。跨库查询支持日期和地点，按每天的时段筛选时请分别查询各图库。

访问 iCloud 照片时，`apple2` 读取 macOS 已同步的图库索引和地点信息，按需通过 PhotoKit 获取预览和原件。`apple`（iCloud 网页）、百度网盘相机备份、华为云相册、OPPO 云相册和小米云相册各自读取 `~/.cloudphotos/<厂商>/catalog.sqlite`。只有地名数据共用 `~/.cloudphotos/addresses.sqlite`。厂商之间没有跨库关联。

```sh
cloudphotos oppo query --address 北京 --only-photos --count --json
cloudphotos query --providers apple,baidu,huawei,oppo,xiaomi --address 北京 --only-photos --count --json
```

`--address` 精确匹配地点或国家，`--place` 匹配地名子串。并发命令只读取所选厂商的默认图库，结果按厂商分组，`--limit` 对每家分别生效。某个图库不可用时，其他结果仍会返回，错误写入标准错误，退出码为 4。

百度网盘相机备份、华为云相册、OPPO 云相册和小米云相册共用下载和校验逻辑。支持离线来源的厂商使用 `cloudphotos-index.json` 描述本地文件，导出清单位于 `DEST/.cloudphotos/manifest.sqlite`。分厂商选择导出目录，旧版清单不会自动迁移。

</details>

<details>
<summary>选片、预览、导出和 JSON 字段</summary>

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

`ID` 来自该厂商查询返回的 `items[].id`，`DEST` 为独立的本地导出目录。常用参数包括可重复的 `--id` 或 `--uuid`、`--uuid-from-file`、`--album`、`--place`、`--only-photos`、`--only-movies`、`--favorite`、`--newest-first` 和 `--limit`。日期含 `--from` 当天，不含 `--before` 当天。`uuid` 每行打印一个匹配 ID，通过 `apple2` 读取当前选中项用 `uuid --selected`。

| 操作 | 共同 JSON 字段 |
| --- | --- |
| `info` | `assets`、`photos`、`videos` |
| `list`、`albums`、`places`、`keywords`、`persons`、`labels` | `count`、`items`，列表内容随来源而异 |
| `query` | `count`、`items[].id/name/type/taken_local`，`--count` 只统计 |
| `thumb`（别名 `some`、`thumbnail`） | `total`、`offset`、`count`、`failed`、`items[].id/path/cached/error` |
| `export DEST` | `dest`、`summary.plan`、`summary.written/skipped/failed`，`apple2` 另有 `summary.missing` |

缩略图优先复用缓存。`--local-only` 禁止联网补图。**iCloud 网页照片库（`apple`）的 `thumb` 和 `thumb --large` 都使用云端 JPEG 缩略图**，不会在本地缩放，也不会在缩略图缺失时下载原件。需要完整分辨率时，请用 `export` 导出原件。

原件保持原格式，`--original-only` 跳过编辑版、实况配对视频和 RAW 附件。转换请在导出后用外部程序处理。以下导出命令按来源选择。

```sh
cloudphotos apple export "$DEST" --id "$ID" --original-only --json
cloudphotos apple2 export "$DEST" --id "$ID" --original-only --download-missing --exportdb --json  # 仅 macOS
cloudphotos baidu export "$DEST" --id "$ID" --original-only --json
cloudphotos huawei export "$DEST" --id "$ID" --original-only --json
cloudphotos oppo export "$DEST" --id "$ID" --original-only --json
cloudphotos xiaomi export "$DEST" --id "$ID" --original-only --json
cloudphotos "$V" verify "$DEST" --json
```

</details>

<details>
<summary>各平台登录命令、权限和索引更新</summary>

- iCloud 照片网页版（`apple`）支持 macOS、Linux 与 Windows。先在 iCloud 设置中开启「通过网页访问 iCloud 数据」，再运行 `cloudphotos apple auth login`。中国大陆账号可加 `--china`。需要双重认证时，在受信任设备上允许登录，再在终端输入六位验证码。收不到通知时，可在验证码提示处输入 `sms` 请求短信。后续查询复用已保存的会话。详见[iCloud 网页照片库](apple/README.md)。
- `apple` 登录后默认建立索引。使用 `--skip-scan` 只登录，首次查询前需运行 `cloudphotos apple scan`。扫描时按需读取原件中的 EXIF，将相机、镜头、ISO、光圈、曝光时间、焦距、拍摄时间和 GPS 等信息分列写入默认配置的 `~/.cloudphotos/apple/catalog.sqlite` 的 `assets` 表。缺失字段留空。用 `cloudphotos apple query --only-photos --details --json` 查看。
- iCloud 照片的 macOS 访问方式（`apple2`）可用 `--library` 指定已同步的系统图库。按需获取云端原件和预览需要 PhotoKit 权限。普通构建按需调用 swiftc，macOS 发行包带预编译辅助程序。详见[通过 macOS PhotoKit 访问 iCloud 照片](apple2/README.md)。
- 小米云相册用 `cloudphotos xiaomi auth login` 在终端显示二维码，用小米手机扫码确认后自动建立索引。详见[小米云相册](xiaomi/README.md)。
- 百度用 `cloudphotos baidu auth login` 直接在终端显示官网二维码，无需浏览器。用百度网盘 App 扫码确认。只读取网盘根目录下各设备的 `来自: 设备名/DCIM/Camera` 相册，也支持全角冒号。
- 华为云相册首次使用可执行 `cloudphotos huawei auth login`。地名反查使用 [gps2city](gps2city/)。
- OPPO 云相册仅在首次或重新登录时使用 macOS 或 Linux 上的独立 Chrome 配置。登录后的扫描、预览与下载全部使用 Go。运行 `cloudphotos oppo auth login`，用 OPPO 手机扫描终端二维码并确认，在专用 Chrome 窗口完成相册授权。窗口自动关闭后由 Go 扫描。
- 百度网盘相机备份、华为云相册、OPPO 云相册和小米云相册会从原件读取 EXIF 和视频定位，保存地址、相机、镜头等信息。使用 `query --details --json` 查看。
- 厂商缓存位于 `~/.cloudphotos/<厂商名>/`。

查询、预览和导出前自动检查一次图库。华为云相册先核对版本和数量，iCloud 照片网页版（`apple`）、百度网盘相机备份、OPPO 云相册和小米云相册分页核对清单。同一平台和账号内，云端照片和视频按资产 ID 匹配。移动相册或改名会更新清单，已读取的元数据和预览仍可复用。不同 ID 即使内容相同也分别处理。若原件被替换但 ID 未变，缓存可能仍显示旧信息。新增 ID 和未完成的读取会补查。`apple2` 每次读取 macOS 已同步的 iCloud 照片索引，同步进度由系统管理。无需手动同步。

云端刷新失败时会在标准错误提示，并在有可用索引时继续读取。账号不匹配时停止。仅查看缓存用 `thumb --local-only`。离线目录和 ZIP 通过 `scan` 重新建索引。

</details>

<details>
<summary>多账号和本地存储目录</summary>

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
├── bin/                      Skill 自动安装的程序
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

不同厂商下同名的配置彼此独立。通过 `apple2` 访问 iCloud 照片时，可用 `--library` 指定路径，原件导出到命令指定的目标目录。

</details>
