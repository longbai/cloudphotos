// Run only in the dedicated official sign-in tab or its OPPO account frame.
// Return the site's own QR payload solely to the terminal renderer.
(async () => {
  if (location.origin === "https://cloud.oppo.com" || location.origin === "https://cloud.heytap.com") {
    if (location.pathname === "/login.html") {
      if (window.locate && !window.locate.toLowerCase().startsWith("zh") &&
          sessionStorage.getItem("ocloud_lang") !== "zh-cn") {
        sessionStorage.setItem("ocloud_lang", "zh-cn")
        location.reload()
      } else if (document.readyState==="complete" && !document.querySelector("iframe") && performance.now() > 2500 && (!window.cloudphotosSigningIn || Date.now()-window.cloudphotosSigningIn > 12000)) {
        const button = document.querySelector(".header_loginBtn")
        if (button) {
          window.cloudphotosSigningIn = Date.now()
          button.click()
        }
      }
    }
    return {status:location.pathname==="/login.html"?"login":"portal"}
  }
  if (!["https://id.oppo.com", "https://id.heytap.com"].includes(location.origin)) return {}
  const text = document.body?.innerText || ""
  const expired = /二维码.{0,8}(失效|过期)|QR code.{0,8}expired/i.test(text)
  if (/安全验证|二次验证|验证身份/.test(document.body?.innerText)) return {status:"verification"}
  if (/协议|条款/.test(document.body?.innerText) && /同意并继续|阅读并同意/.test(document.body?.innerText)) return {status:"agreement"}
  if (!expired && /扫码成功|扫描成功|请在手机.{0,10}确认|已扫码|已扫描|等待.{0,6}确认|scanned|confirm on your phone/i.test(text))
    return {status:"scanned"}
  if (/登录成功|已确认|授权成功|正在登录/.test(text)) return {status:"confirmed"}
  if (/登录失败|登录异常|操作频繁|网络异常|账号异常/.test(text)) return {status:"failed"}
  const visible = e => e.offsetWidth && e.offsetHeight
  const button = text => [...document.querySelectorAll("div,span,button,a")]
    .reverse().find(e => visible(e) && text.test(e.textContent.trim()))
  const panel = document.querySelector('[class*="_qrcode_"]')
  const refresh = button(/^(点击刷新|刷新二维码|重新获取二维码|刷新|重新加载|重新扫码|Refresh|Reload)$/i)
  if (expired || (refresh && panel && visible(panel))) {
    if (!window.cloudphotosRefresh) {
      window.cloudphotosRefresh = true
      const action = refresh || panel?.querySelector('[class*="refresh" i]') || panel
      action?.click()
    }
    return {status:"expired"}
  }
  window.cloudphotosRefresh = false
  if (!panel || !visible(panel)) {
    const scan = button(/^(扫码登录|Scan QR code|Sign in with QR code)$/i)
    if (scan) { scan.click(); return {status:"select QR"} }
    else if (document.body.innerText.includes("其他登录方式")) return {unavailable:true}
    return {}
  }

  if (typeof BarcodeDetector === "undefined") return {status:"unsupported"}
  const image = panel.querySelector("img")
  if (!image?.complete || image.naturalWidth < 100 || !visible(image)) return {}
  const {x,y,width,height} = image.getBoundingClientRect()
  return {x,y,width,height,status:"QR visible"}
})()
