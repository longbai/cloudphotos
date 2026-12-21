# 扫码授权记录与验证范围

2026-12-19 至 20 日。Chrome 仅用于对照，命令行客户端不启动浏览器。

## 2026-12-20 纯 Go 实测通过

终端扫码一次，手机确认后登录命令退出码为 0。测试程序复用正式 CLI 的登录逻辑，通过 HTTP Transport 记录脱敏信息。全程未启动浏览器。随后两次独立运行正式客户端 `cloudphotos huawei auth status --verify --json`，均返回 `logged_in: true`，退出码为 0。当时的 session.json 和 Cookie 副本权限均为 0600。当前版本只保存 `~/.cloudphotos/huawei/session.json`。

| 阶段 | 请求顺序与结果 |
| --- | --- |
| 初始化 | GET / → POST /CAS/IDM_W/ajaxHandler/login/getPageInfo → POST /DimensionalCode/getqrInfo，均为 200 |
| 手机确认 | POST /DimensionalCode/async 三次 → POST /CAS/IDM_W/ajaxHandler/codeRemoteLogin，均为 200 |
| 授权 | GET /others/login.action 302 → GET /oauth2/v3/authorize 200 → POST /oauth2/ajax/getLoginWay 200 → GET /CAS/remoteLogin 302 → GET /oauth2/v3/loginCallback 200 → POST /oauth2/ajax/login 200 |
| 首页 | GET /homeTransit 302 → GET /home 200，收到 CSRFToken Cookie |
| 初始化参数 | POST /html/getCommonParam 返回 HTTP 200、业务码 0，JSON traceId 格式正确，无 CSRF 响应头 |
| 账号校验 | POST /html/getHomeData 返回 HTTP 200、业务码 0、isLogin 为 1、userid 非空。JSON traceId 与 x-hw-trace-id 相同，请求和响应均有 CSRFToken 头 |

此次测试仅验证登录和短期会话复用，尚未验证长期续期。后续的相册枚举与下载见[图库读取与导出](gallery.md)。

## 浏览器访问记录

以下顺序来自独立 Chrome 窗口的网络事件。最初的记录器只保存了页面、XHR、Fetch 的请求路径及部分字段名，未保留完整请求头、JSON 请求体和响应码。此处不把进入首页视为通过了账号校验。

| 顺序 | 站点 | 请求 | 观察到的动作 |
| --- | --- | --- | --- |
| 1 | cloud.huawei.com | GET /others/login.action | 携带 siteID、countryCode、ticket |
| 2 | oauth-login.cloud.huawei.com | GET /oauth2/v3/authorize | 进入授权页 |
| 3–4 | 同上 | GET /oauth2/config/getBaseSwitchInfo，POST /oauth2/ajax/getLoginWay | 加载配置，提交授权参数 |
| 5 | id1.cloud.huawei.com | GET /CAS/remoteLogin | 华为账号会话跳转 |
| 6 | oauth-login1.cloud.huawei.com | GET /oauth2/v3/loginCallback | 收到 ticket、flowID、nonce 等字段 |
| 7–8 | 同上 | GET /oauth2/config/getBaseSwitchInfo，POST /oauth2/ajax/login | 加载配置并提交回调参数 |
| 9–10 | cloud.huawei.com | GET /homeTransit，GET /home | 用 code 进入首页 |
| 11–13 | 同上 | POST /html/getCommonParam、/html/getHomeData、/html/queryCookieValuesByNames | 初始化首页、读取账号数据和网页 Cookie 信息 |
| 14–18 | 同上 | GET /heartbeatCheck，POST /notify、/nsp/getInfos、/nsp/getUserSpace、/payment/getUserGradeInfo | 首页后台请求 |

浏览器中观察到 shareToken、CSRFToken、userId 等 Cookie 名称。Chrome 退出后，旧版 CLI 另行请求 /cloudphoto/getUserInfo 收到 404。该路径没有出现在上述浏览器记录中。

## 网页代码与独立实测

根据[华为云空间公开脚本](https://cloud.huawei.com/static/js/hiCloudNotices.420e928d37367c64dc94.17.1.0.300.js)中的共享请求函数核对首页接口。版本为 17.1.0.300。这部分依据是网页代码，不能还原当时的逐字节请求。

- 两个接口都 POST JSON，使用 `traceId` 字段，格式为 `00001_02_<Unix 秒>_<8 位非零数字>`。每次生成新值。getHomeData 的 `x-hw-trace-id` 请求头与本次 JSON 值相同。
- 公共请求头包括 `x-hw-device-category: Web`、`x-hw-device-type: 7`、`x-hw-client-mode: frontend`、`x-hw-os-brand: Web`。
- 网页对响应头 CSRFToken 做 encodeURIComponent 编码，放入 shareToken。后续请求使用 shareToken 的值作为 CSRFToken 请求头。
- 未登录实测 getCommonParam 接收空 JSON 时返回 HTTP 200、业务码 -1、illegal param。仅添加上述 traceId 后返回 HTTP 200、业务码 0、success。表单格式曾收到 415。
- 纯 Go 实测已走到 /home。之前的 getHomeData 请求缺少 traceId，收到 HTTP 401。补齐请求参数后，新的真实账号测试已成功，详见上表。

## 验收条件

通过 `go test ./...` 回放模拟授权、账号校验、保存及重新加载。运行 `go test -tags live ./internal/source -run '^TestLiveCommonParam$' -count=1` 可单测公开初始化接口，不会申请二维码。完整登录需同时满足 getHomeData 返回业务码 0、有效 userid，以及独立进程重新载入后通过 auth status --verify。

后续浏览器对照按请求编号记录跳转状态、请求类型、JSON 和表单字段名、traceId 格式及头体一致性、响应状态、业务码、Cookie 名称与 CSRF 更新。不得记录二维码内容、票据、账号值、Cookie 值或带查询参数的完整 URL。
