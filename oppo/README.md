# OPPO 云相册

使用 [OPPO 云服务网页版](https://cloud.oppo.com/module.html#/photo) 当前相册数据源。云端只读。只有首次登录或会话过期后重新登录需要 macOS 或 Linux 上的 Chrome 或 Chromium。授权交接后立即关闭浏览器。会话检查、全库扫描、预览和原件下载均由 Go 直接发起 HTTPS 请求。可用 `CLOUDPHOTOS_CHROME` 设置浏览器可执行文件路径。

```sh
cloudphotos oppo auth login
cloudphotos oppo auth status
cloudphotos oppo scan
cloudphotos oppo scan --gps-only
cloudphotos oppo info --json
cloudphotos oppo albums --json
cloudphotos oppo query --only-photos --limit 10 --details --json
cloudphotos oppo thumb --only-photos --limit 3 --json
cloudphotos oppo thumb --id "$ID" --large --json
cloudphotos oppo export "$DEST" --id "$ID" --original-only --json
cloudphotos oppo verify "$DEST" --json
```

- 默认用专用 Chrome 窗口加载官网，先用 OPPO 手机扫描终端最新的二维码并确认，再在同一窗口完成相册授权。二维码过期会刷新，请勿分享。仅在需要跳过终端二维码并手动登录时用 `auth login --browser`。默认自动扫描，用 `--skip-scan` 可只登录。浏览器配置、图库索引和预览缓存位于 `~/.cloudphotos/oppo/`，不同账号请使用不同的 `--profile`。不要同时打开同一配置。用 `auth logout` 清除本地会话和专用浏览器配置，保留索引和预览。
- 每个 profile 的 `oppo-session.json` 含登录凭据，以明文保存在本机，文件权限为 `0600`。不要分享或提交。旧版本只有 Chrome 配置时，运行一次 `cloudphotos oppo auth login --skip-scan` 完成会话交接。会话失效时命令提示重新登录，不会自行启动浏览器。
- 扫描分页读取相册、成员和照片列表。列表扫描失败时保留上次成功的索引。只覆盖网页选中的数据源，不合并其他设备备份。日期优先使用拍摄时间，缺失时使用网页分组日期。优先保留列表坐标。扫描会分段读取照片原件的 EXIF 和视频定位，按坐标离线匹配中英文地址。首次初始化共享地名库可能下载 GeoNames 数据，可用 `--address-file` 指定本地文件。
- 首次读取原件会产生流量。用 `--skip-gps` 跳过原件元数据，按 Ctrl+C 暂停后用 `scan --gps-only` 续扫，也可加 `--from YYYY-MM-DD --before YYYY-MM-DD` 限定日期。服务器不支持分段读取时只能读取文件头，需要其他片段的项目会报告失败，可稍后重试。
- 查询可离线使用。预览从服务端获取，`--local-only` 只读缓存。导出由 Go 将原件流式写入目标目录的临时文件，复用华为的重试、校验及提交逻辑，不支持分段续传。沿用华为导出器的 `.huaweiphotos/manifest.sqlite` 校验清单，建议分目录导出。
- 网页接口可能随站点更新变化。运行 `CLOUDPHOTOS_TEST_CHROME=1 go test ./oppo -v` 可用临时浏览器和本地模拟网页验证桥接。运行 `CLOUDPHOTOS_TEST_HOME=1 CLOUDPHOTOS_TEST_QR_REFRESH=1 go test ./oppo -run TestInspectHome -count=1` 验证官网换码，无需扫码。

## 相机和镜头

已有云端索引可直接运行 `cloudphotos oppo scan --gps-only` 补读照片，包括已有坐标的照片。首次补扫会产生原件读取流量。成功检查过的同一版本无需重复读取。用 `cloudphotos oppo info --json` 查看 `with_camera`、`with_lens` 和 `exif_pending`。

`cloudphotos oppo query --only-photos --details --json` 可离线查看经纬度、地址和 `exif`。照片提供时，记录相机厂商和型号（Make、Model）、镜头厂商和型号（LensMake、LensModel）、焦距（毫米）、光圈、曝光时间（秒）、ISO、拍摄时间和时区偏移。缺失字段省略。SQLite 的 `photo_exif` 表按 `gps_cache.key` 关联，`data` 为 JSON，JSON null 表示已检查但未读到这些字段。
