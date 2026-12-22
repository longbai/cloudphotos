# 百度网盘相机相册

仅支持百度网盘根目录下的 `来自: 设备名/DCIM/Camera` 和 `来自：设备名/DCIM/Camera`。每个匹配的设备目录对应一个相册。程序分页查看根目录，直接检查相机路径，只索引该目录里的照片和视频。跳过子目录、非媒体文件和其他备份。

## 扫码登录

```sh
cloudphotos baidu auth login
cloudphotos baidu auth status
cloudphotos baidu albums --json
```

默认由 Go 直接请求百度网盘登录二维码，在终端显示，无需 Chrome。用百度网盘 App 扫码并在手机上确认。未扫码时，满 90 秒后在本轮状态查询结束时自动换码。扫码后等待手机确认，期间不换码。整个登录过程最长 15 分钟。

遇到额外网页验证时，在 macOS 或 Linux 上运行 `cloudphotos baidu auth login --browser` 打开独立的 Chrome 窗口，可用 `CLOUDPHOTOS_CHROME` 指定 Chromium 可执行文件。账号验证成功后浏览器关闭。

登录默认建索引，首次扫描会分段读取原件，耗时和流量随文件数量增加。仅登录可用 `auth login --skip-scan`，之后运行 `cloudphotos baidu scan`。

默认配置在 `~/.cloudphotos/baidu/`。其中 `session.json` 和 `baidu-browser/` 包含登录凭证，请勿分享。其他账号请使用[独立配置](../README.md#云账号与本地目录)。`auth logout` 清除当前配置的本地会话和专用浏览器目录，保留索引与预览。

## 查询与导出

```sh
cloudphotos baidu info --json
cloudphotos baidu query --album "$DEVICE" --only-photos --limit 10 --details --json
cloudphotos baidu query --address 北京 --only-photos --count
cloudphotos baidu thumb --only-photos --limit 12 --json
cloudphotos baidu export "$DEST" --id "$ID" --original-only
cloudphotos baidu verify "$DEST"
```

`DEVICE` 是相册列表中的设备名称，`ID` 来自查询结果，`DEST` 是本地导出目录。预览仅使用服务端缩略图，不可用时报告失败。导出只写入本地副本和清单。

读取图库前会核对清单。照片、视频及拍摄参数保存在独立的 `catalog.sqlite`。同一版本的元数据成功读取后，即使没有坐标、相机或镜头信息也不会重复请求。已有坐标通过共享地名库离线反查。日期筛选使用 EXIF 原始拍摄时间，缺失时保留为空，不用网盘文件修改时间代替。列表读取失败时保留上次成功的索引。

网盘网页接口可能变化。目录分页和原件读取参考 [BaiduPCS-Go 的目录接口](https://github.com/qjfoidnh/BaiduPCS-Go/blob/main/baidupcs/prepare.go)及[下载接口](https://github.com/qjfoidnh/BaiduPCS-Go/blob/main/baidupcs/download.go)。
