# Apple 照片权限与终端预检

严格遵守主技能的命令执行铁律：**所有命令禁止用管道符 `|`、`&&`、`;` 或多行脚本串联执行；每次只运行一条命令，确认退出码与输出 OK 后才能执行下一条。** 以下示例以 `cloudphotos` 表示可执行程序（未在 PATH 时直接调用 `"${CODEX_HOME:-$HOME/.codex}/skills/cloudphotos/scripts/run"`）。

## 必须开启的 macOS 访问权限

在 macOS「系统设置 → 隐私与安全性」中，需为实际运行命令的终端或宿主应用（如系统「终端 / Terminal」、iTerm2 等）开启对应权限：

- **完全磁盘访问权限（Full Disk Access）**：只读打开 `~/Pictures/*.photoslibrary/database/Photos.sqlite`、搜索索引以及图库内的 `originals/`、`derivatives/` 必须开启。未开启时访问图库会报错 `operation not permitted`。
- **照片（Photos）**：给同一终端应用开启照片完全访问权限。用于通过 PhotoKit 请求缺失缩略图和大图、`export --download-missing` 从 iCloud 补取原件、读取 `smart-albums` / `shared-albums` 以及 `--photokit` 检查。未开启时会报错 `Photos access denied`。
- **自动化（Automation → 照片）**（按需）：仅在使用 `uuid --selected`、`inspect`、`show`、`--use-photos-export` 或检查「照片」应用当前打开的图库（`active`）时需要允许该终端控制「照片」。

## 开启权限后必须新开终端

- macOS 的隐私授权按宿主应用绑定在进程启动时的权限上下文上，Agent 后台进程与用户的终端应用权限彼此独立。
- **在系统设置里打开上述权限后，必须完全退出原终端应用并新开一个终端窗口再执行命令**（系统设置提示“退出并重新打开”时按提示重启终端）。
- 如果继续在修改权限前就已打开的旧终端会话里执行，或在未获授权的宿主进程中直接运行，新权限不会生效，访问仍会失败（继续报 `operation not permitted` 或 `Photos access denied`）。
- 遇到权限拒绝时，不要在当前无权限进程中反复重试触发系统弹窗，也不要将失败误判为空图库；提示用户开启权限并**新开终端**后再运行。

## 新开终端后的预检步骤

在新开的已授权终端**单独**执行以下预检命令（存在多个 `.photoslibrary` 时加上 `-l "$LIB"`），等预检返回并确认权限就绪后，再执行后续单条查询、预览或导出命令：

```sh
cloudphotos apple preflight --photokit
```

根据返回的 JSON 字段确认可用能力：

- `database_readable: true`：可逐条执行 `list`、`info`、`query`、`places`、`albums`、本地缓存 `thumb --local-only` 及本地已下载原件的 `export`。
- `photokit_ready: true`：可通过 PhotoKit 补齐缺失预览、下载 iCloud 缺失原件（`--download-missing`）并读取智能相簿与共享相簿。
- `active: true`：「照片」应用当前打开的正是目标图库，可执行选中项读取与定位。

若当前进程无法为系统图库开启上述权限，可改用其他位置拥有完整目录结构的独立图库副本并通过 `-l /path/to/Backup.photoslibrary` 做本地只读查询与导出（副本不支持 PhotoKit 从 iCloud 补取缺失原件）。
