# 小米云相册

## 扫码登录

```sh
cloudphotos xiaomi auth login
cloudphotos xiaomi auth status --json
cloudphotos xiaomi --profile work auth login
cloudphotos xiaomi --profile work auth logout
```

登录使用[小米账号扫码登录](https://account.xiaomi.com/fe/service/login/qrcode?_locale=zh_CN)的云服务授权流程。终端直接显示二维码，无需打开浏览器。用小米手机的「扫一扫」扫码并在手机上确认。二维码按服务端有效期刷新，整个登录过程最多等待 15 分钟。按 Ctrl+C 可取消。

程序只读请求云相册列表，验证通过后保存云服务会话。默认位置为 `~/.cloudphotos/xiaomi/session.json`，其他配置使用 `~/.cloudphotos/xiaomi/profiles/<名称>/session.json`。请勿分享二维码或会话文件。换账号请用不同的 `--profile`。

`auth status` 在线检查云相册访问权限，会话失效后请重新扫码。`auth logout` 只清除当前配置的本地会话。登录后默认扫描相册。只想登录时加 `--skip-scan`。

## 扫描、查询和下载

```sh
cloudphotos xiaomi scan --json
cloudphotos xiaomi albums --json
cloudphotos xiaomi query --only-photos --details --limit 10 --json
cloudphotos xiaomi query --address 北京 --count --json
cloudphotos xiaomi thumb --limit 6 --json
cloudphotos xiaomi thumb --large --id "$ID" --json
cloudphotos xiaomi export "$DEST" --id "$ID" --original-only --json
cloudphotos xiaomi verify "$DEST" --json
```

从查询结果的 `items[].id` 选择 `ID`，用 `DEST` 指定本地导出目录。预览读取服务端缩略图，导出通过小米提供的下载授权读取原件，支持断点续传。所有操作对云端只读。

查询、预览和导出前自动核对相册和文件清单。仅对新增、变更或上次未完成的文件分段读取元数据。坐标优先使用相册清单，缺失时从原件读取。相机、镜头、焦距、光圈等 EXIF 字段按列写入独立的 `catalog.sqlite`，没有的字段留空。地名解析与其他云相册共用本地地址库。
