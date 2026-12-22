// Runs in the dedicated OPPO tab. Hand off only the signed-in profile.
async ({op, account}) => {
  const waiting = state => op === "ready" ? {waiting: state} : null
  if (location.protocol === "chrome-error:") return waiting("network")
  if (!["https://cloud.oppo.com", "https://cloud.heytap.com"].includes(location.origin))
    return waiting("sign-in redirect")
  if (["/cutnotice.html", "/serviceclosure.html"].includes(location.pathname))
    return waiting("service notice")
  if (location.pathname !== "/module.html") {
    // A successful login may finish on the portal instead of returning to Photos.
    if (op === "ready" && ["/", "/index.html", "/home.html"].includes(location.pathname)) {
      // Use the portal's own click handler so it can request any extra verification.
      const link = [...document.querySelectorAll(".index_list a")].find(a =>
        /^(相册|云相册|照片|Photos|Gallery|Albums)$/i.test(a.textContent.trim())) ||
        [...document.links].find(a => a.origin === location.origin &&
        a.pathname === "/module.html" && a.hash === "#/photo")
      if (link && !sessionStorage.getItem("cloudphotosOpened")) {
        sessionStorage.setItem("cloudphotosOpened", "1")
        link.click()
      }
      return waiting("portal")
    }
    return waiting("outside Photos")
  }
  if (!window.globleVue) return waiting("web app loading")
  const queue = [window.globleVue]
  let view
  while (queue.length) {
    const vm = queue.shift()
    if (vm.fetchPhotoData && vm.getSignBridge && vm.currentDevice?.modeType != null) {
      view = vm
      break
    }
    queue.push(...vm.$children)
  }
  if (!view) throw Error("gallery component unavailable")

  // OPPO module.html uses webpack 4. Use its own authenticated client.
  if (!window.cloudphotosModules) {
    window.webpackJsonp.push([[], {cloudphotosRead(module, exports, load) {
      window.cloudphotosModules = load
    }}, [["cloudphotosRead"]]])
  }
  const load = window.cloudphotosModules
  const client = load("ff59").a, urls = load("9ca4").a, util = load("68d1")
  const {modeType: businessType, deviceId} = view.currentDevice
  const digest = util.l("USER_ID_DIGEST")
  if (!digest) throw Error("account identity unavailable")
  const identity = JSON.stringify([digest, businessType, deviceId])
  if (account && identity !== account) throw Error("account changed")
  if (op === "session") {
    const token = util.l("TOKENKEY")
    return {identity, origin:location.origin, api:new URL(urls.photocount,location.href).origin,
      token, ctoken:util.m(token), agent:navigator.userAgent}
  }
  if (op !== "ready") throw Error("unsupported login step")
  const result = await client.encryptPost(urls.photocount, {businessType, deviceId}, {}, true)
  if (result?.code !== 200 || !result.data) throw Error("read failed")
  return identity
}
