# 图库功能与使用示例

按 [osxphotos 的功能清单](https://rhettbull.github.io/osxphotos/cli.html) 组织。huawei 使用自己的 SQLite 索引、查询结果、模板和导出清单，所有功能直接通过命令使用。

## 功能对照

| 工作 | 命令 | 范围 |
| --- | --- | --- |
| 浏览统计 | `list`、`info`、`albums -s`、`places`、`keywords`、`labels`、`persons` | 读取当前索引。同名相册分列，选择时用 `--album-id` |
| 搜索与检查 | `query`、`inspect ID`、`show ID`、`dump`、`uuid` | 组合条件，查看详细元数据，批量输出报表和 ID。show 展示本地记录 |
| 导入 | `import PATH...` | 将目录、ZIP 注册到离线 Profile 并建立索引。原件留在原处，导出时需能访问原路径 |
| 批量编辑 | `edit` 或 `batch-edit` | 标题、描述、收藏、关键词、人物名、标签、本地相册、经纬度和地点名称 |
| 校正时间 | `timewarp` | 按秒偏移拍摄时间、指定本地时间或修正时区偏移量 |
| 补定位 | `add-locations` | 在指定时间窗口内选择拍摄时间最近、有可靠坐标的项目。推算结果单独标记 |
| 对比和同步 | `compare`、`sync` | 按主资源 SHA-256 比较完整内容，跨 Profile 复制本地元数据 |
| 备份 | `template`、`export` | 模板、预演、增量更新、传输重试、JSON/XMP 旁车 |
| 检查备份 | `exportdb DEST`、`orphans DEST`、`verify DEST` | 分别查看导出记录、列出未登记文件、校验受管文件摘要。不会自动清理文件 |

## 选片与报表

```sh
cloudphotos huawei query --ext heic --from-time 08:00 --to-time 12:00 --count
cloudphotos huawei query --regex '^IMG_[0-9]+' --newest-first --limit 10
cloudphotos huawei query --regex '旅行|假期' --match-template '{album}' --count
cloudphotos huawei query --near 30.259,120.139 --radius-km 2 --only-photos
cloudphotos huawei query --quiet --print '{id} {created.date} {stem} {place.name,未知}'
cloudphotos huawei query -f id '{id}' -f album '{album}' -f date '{created.date}' --limit 10
cloudphotos huawei uuid --favorite | cloudphotos huawei export ~/Pictures/Huawei --uuid-from-file - --export-by-date --dry-run
```

- `query` 默认表格，`--json` 返回包含 items 的对象，`dump` 默认详细 CSV。`--field 列名 模板` 可重复，输出自定义 CSV 或 JSON 数组。`template -T` 在每项上渲染一行文本。
- 时间戳支持本地 ISO 时间和 RFC 3339。带时间的上界不包含该时刻。带时区的比较会排除时区未知的记录。纯日期的 `--to-date` 包含当天。
- 文件名和地点默认按子串忽略大小写。`--case-sensitive` 开启精确大小写，正则默认区分大小写，`-i` 可忽略大小写。地理半径基于原始坐标，单位为公里，默认 1 公里。
- `uuid` 输出本库 ID。`--uuid-from-file` 和 `--skip-uuid-from-file` 每行一个 ID，忽略空行和以 # 开头的注释。路径 `-` 读取标准输入。空的包含清单选中零项。

## 编辑、校时与定位

```sh
cloudphotos huawei edit --favorite --add-keyword 精选 --add-album 精选 --details
cloudphotos huawei edit --id "$ID" --set-title 日落 --set-favorite --add-person 小明 --add-label 风景
cloudphotos huawei edit --id "$ID" --set-gps 30.259,120.139 --set-place 西湖
cloudphotos huawei timewarp --album 旅行 --shift=-1h --offset +08:00
cloudphotos huawei add-locations --window 5m --details
cloudphotos huawei query --inferred-gps --details
cloudphotos huawei query --local-edits --count
cloudphotos huawei edit --inferred-gps --reset-gps
cloudphotos huawei edit --id "$ID" --reset
```

这些修改命令默认仅预览，`--details` 输出拟保存的本地覆盖值。确认范围后给对应命令添加 `--apply`。未指定筛选条件时处理整个在库集合。`--reset-gps` 清除本地坐标、推算标记和地点覆盖值。`--reset` 清除此项全部本地修改，恢复来源值。

SQLite 将本地修改与来源扫描结果分开保存。相同 ID 且来源版本未变时，重新扫描仍能看到修改。原始 GPS 缓存不受影响。调整 `--offset` 只更改时区标记。计算定位时，时区已知的记录按绝对时间互比，其余仅在本地时间之间比较。已有坐标、GPS 待检查及缺少时间的项目跳过。已推算坐标不作下一次推算的依据。拍摄时间可能来自云端创建时间，行车、跨时区等情况下可能推算错误。

## 跨库工作流

```sh
cloudphotos huawei --profile archive import ~/Pictures/Archive --digest
cloudphotos huawei compare default archive --details
cloudphotos huawei --profile archive sync default --details
cloudphotos huawei exportdb ~/Pictures/Huawei --details
cloudphotos huawei orphans ~/Pictures/Huawei
cloudphotos huawei verify ~/Pictures/Huawei
```

`compare` 对相同摘要的副本逐个配对。没有摘要的项目单独列出。多组件项目仅比较主文件。`--profile archive sync default` 从 default 复制到 archive，只匹配来源库中唯一的主文件摘要，跳过未计算或有歧义的项目。会采用来源的可用标题、描述、收藏、拍摄时间和坐标，合并关键词、人物、标签和相册名。使用 `--apply` 保存到目标库。此命令不会传输媒体或删除相册。

`orphans` 扫描已导出目录内没有登记在清单中的常规文件，跳过管理目录和符号链接。这些文件可能是有意放入的其他文件，不会自动删除。

## 功能边界

- 华为云访问只读。共享图库、回收站、原件 EXIF 写回、Apple Photos 界面控制和设备私有分析数据未接入。
- 人物名与标签支持手动维护、查询和导出。自动人脸聚类、场景识别、视频转码、复杂模板表达式和嵌入式脚本尚未实现。
- 原件、独立动态照片组件、RAW、编辑版本以来源明确提供的关系为准。时间、位置、标签未知时不伪造内容。
- 导出默认目录为 `{year}/{month}`，文件名为 `{stem}.{ext}`。自定义文件名需自行保留扩展名。多值模板使用逗号合并。临时传输错误由 `--retry` 控制，默认重试 4 次。JSON/XMP 旁车和详细 CSV 可能包含精确坐标，分享前请检查。

## 一次查询贯穿整个流程

以下示例选取两个相册中 2025 年的照片，按拍摄日期归档。数组写法适用于 Bash 和 Zsh。

```bash
filters=(--album '相机' --album '旅行' --year 2025 --only-photos)
cloudphotos huawei query "${filters[@]}" --count
cloudphotos huawei query "${filters[@]}" --newest-first --limit 10 --json
cloudphotos huawei template '{year}/{month}/{stem}.{ext}' "${filters[@]}" --limit 5
cloudphotos huawei export ~/Pictures/Huawei "${filters[@]}" --dry-run
cloudphotos huawei export ~/Pictures/Huawei "${filters[@]}" --update --report run.jsonl
```

同一张照片属于两个相册时只计一次。项目数与文件数分别报告，一张动态照片可能有两个媒体文件。template 展示模板渲染结果，不检查目标盘，最终冲突路径以 export --dry-run 为准。

## 原生查询契约

| 类别 | 常用选项 | 规则 |
| --- | --- | --- |
| 身份和名称 | --id、--album、--album-id、--name | ID 精确匹配，名称按原文件名子串匹配。云端 ID 不假设为 UUID |
| 时间 | --year、--from、--before、--from-date、--to-date | 日期用 YYYY-MM-DD。from-date 等同 from，to-date 包含当天，before 不含当天，两种上界不能并用 |
| 类型 | --only-photos、--only-movies、--type | 前两者分别等价于 --type photo 和 --type video，动态照片主项按照片计 |
| 属性 | --favorite、--not-favorite、--edited、--live、--has-raw、--screenshot | 仅依据已确认的属性，未知值不匹配正向或反向条件 |
| 元数据 | --keyword、--person、--place、--label、--title、--description | 使用来源字段及本地编辑值，不自动上传照片做识别 |
| 大小与完整性 | --min-size、--max-size、--duplicate、--missing | 大小按主资源字节数，重复检测按原始组件集合的角色及 SHA-256，缺摘要时报告未判定数。离线磁盘、登录失效不算丢失 |
| 结果 | --count、--details、--newest-first、--limit、--json、--format csv | --json 等同 --format json。先去重再排序和截取，--count 统计截取后的项目数。--details 包含来源、相册、组件、质量及字段可用性 |

同类多值按 OR 组合，不同条件按 AND 组合。互斥开关同时出现时报参数错误。query、template 和 export 共用筛选、排序和截取逻辑，输出专用参数只在对应命令开放。info --capabilities 列出当前来源支持的字段和组件。完全不支持的条件返回退出码 2，部分记录缺字段时报告未知数量。

## 导出契约

- 默认保留来源提供的原件、编辑版和配套资源，按角色区分文件名。单容器动态照片保持原样，不为跳过视频而重编码。无法区分版本时明确报告能力限制。
- --update 处理新增、变化、缺失和已知损坏的输出。--only-new 只处理从未成功导出的项目。--update-errors 只重试最近仍失败的项目。三种模式互斥，均与当前筛选取交集。
- --report 写 JSONL，每条含项目 ID、组件角色、目标相对路径、动作、字节数和错误码。与 --dry-run 同用时报告写到标准输出，使用 --report -，禁止指定文件路径。
- --sidecar json 保留规范化项目字段和组件信息。XMP 只映射能表达的字段。--touch-file 只调整新生成的副本，缺可靠时间时保留写入时间并记录原因。

## 回归样例

构造三个拍摄于 2025 年的项目 A、B、C。相机相册包含 A、B，旅行相册包含 B、C。A 为普通照片，B 为带独立视频的动态照片，C 为普通视频。令 A 已收藏，B 收藏状态未知，C 未收藏。

1. 上述示例应选中 A、B 共两项，默认导出三个媒体文件。加 --skip-live 后剩两份照片。
2. 全库 --not-favorite 仅返回 C。没有收藏字段的 ZIP 来源应报能力不支持。
3. 再次 --update 不写入媒体。若仅 B 的相册变更，开启 JSON 旁车时只更新 B 的旁车。
4. 模拟 B 视频写入失败。--update-errors 只补齐该视频及相关记录，保留已经成功的照片。
