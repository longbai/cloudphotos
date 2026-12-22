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
- 每次读取图库前自动分页核对清单，补查新增、变化和上次失败的元数据。刷新失败时提示并使用已有索引。预览从服务端获取，`--local-only` 只读缓存。导出由 Go 将原件流式写入目标目录的临时文件，由公共下载包重试、校验并提交，不支持分段续传。导出清单位于 `DEST/.cloudphotos/manifest.sqlite`，建议分目录导出。
- 网页接口可能随站点更新变化。运行 `CLOUDPHOTOS_TEST_CHROME=1 go test ./oppo -v` 可用临时浏览器和本地模拟网页验证桥接。运行 `CLOUDPHOTOS_TEST_HOME=1 CLOUDPHOTOS_TEST_QR_REFRESH=1 go test ./oppo -run TestInspectHome -count=1` 验证官网换码，无需扫码。

## 相机和镜头

已有云端索引可直接运行 `cloudphotos oppo scan --gps-only` 补读照片，包括已有坐标的照片。首次补扫会产生原件读取流量。成功检查过的同一版本无需重复读取。用 `cloudphotos oppo info --json` 查看 `with_camera`、`with_lens` 和 `exif_pending`。

`cloudphotos oppo query --only-photos --details --json` 可查看经纬度、地址和拍摄参数。EXIF 字段直接写入本库 `assets` 表，缺失值为 SQL NULL。地名与经纬度有索引，EXIF 列按需筛选。下面的 SQL 只查询当前快照。

```sql
SELECT name, camera_model, lens_model, focal_length_mm, focal_length_35mm,
       digital_zoom_ratio, aperture, exposure_seconds, iso
FROM assets
WHERE scan_id = (SELECT value FROM meta WHERE key = 'active_scan')
  AND type = 'photo' AND missing = 0 AND aperture <= 2.0
ORDER BY taken_local DESC;
```

`digital_zoom_ratio` 取自 EXIF 数码变焦标签，不能用来推断光学镜头倍率。焦距单位为毫米，曝光时间单位为秒。
