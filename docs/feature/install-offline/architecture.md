# 缓存与服务器响应头

## 组成

- `web/index.html` 声明 Web App Manifest、图标、`viewport-fit=cover` 的 viewport 与 iOS 独立窗口元数据。所有地址由 Vite `base` 加上 `PUBLIC_BASE_URL` 的路径前缀，Go 服务按同一前缀剥离后提供静态文件。
- `manifest.webmanifest` 的 `id`、`start_url` 与 `scope` 都是相对路径 `./`，跟随 Manifest 所在目录。图标由仓库内的 SVG 源文件生成：192、512 两个 `any` 图标，一个 512 `maskable` 图标（声波位于中心 40% 半径的安全区内），180 像素不透明 `apple-touch-icon` 与 favicon。
- Service Worker 在构建时从 TypeScript 入口打包为 `<base>/sw.js`，构建插件写入构建版本与预缓存清单。页面只在生产构建注册它，注册地址与作用范围都是 `BASE_URL`。
- `theme-color` 只有一个 meta：首屏由 `theme.js` 设置，之后由主题状态在切换主题或系统配色变化时更新。

## 请求处理 {#routing}

| 请求 | 处理 |
| --- | --- |
| `<base>api/` 下的任何请求，包括音频流、上传、事件流与导出 | 不拦截，直接走网络 |
| 非 GET、带 `Range` 头、跨域或在作用范围之外的请求 | 不拦截 |
| 应用路由的页面导航 | 先请求网络；网络失败时返回预缓存的 `index.html` |
| `<base>assets/` 下带内容哈希的文件 | 先查缓存，未命中再请求网络并写入当前版本缓存 |
| 预缓存的界面文件（`theme.js`、Manifest、图标） | 先请求网络，失败时用缓存 |
| 其它请求 | 不拦截 |

不缓存任何 API 响应，缓存中只有所有账号共用的界面文件，因此退出登录、换账号都不需要清理缓存，也不会显示其它账号的数据。

## 生命周期 {#lifecycle}

1. 安装时把 `index.html`、`theme.js`、Manifest、图标和入口 JS/CSS 预缓存到 `voices-shell-<构建版本>`。字体等按需加载的资源在首次使用时进入缓存。
2. 新版本安装后进入等待状态，不自动接管页面。已有旧版本控制页面时，页面显示更新提示；用户点刷新后页面请求新 Worker 立即激活，在控制者切换后重新加载本标签页。
3. 激活时删除其它构建版本的 `voices-shell-*` 缓存，并接管已打开的页面。
4. 页面回到前台和每隔一小时调用一次更新检查。

## 服务器响应头 {#headers}

- `index.html`（包括应用路由的回退）、`sw.js`、`manifest.webmanifest` 返回 `Cache-Control: no-cache`，浏览器每次都向服务器确认，能及时发现新版本。
- `manifest.webmanifest` 的 `Content-Type` 为 `application/manifest+json`。
- `<base>assets/` 下的文件名带内容哈希，返回 `Cache-Control: public, max-age=31536000, immutable`；不存在的文件不带该头。
- 现有 CSP 的 `default-src 'self'` 已允许同源的 Service Worker 与 Manifest，不需要放宽。
