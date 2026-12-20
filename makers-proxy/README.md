# sparkkeep-makers-proxy

SparkKeep 的 EdgeOne Makers 边缘代理：在 Makers 上提供 HTTPS 入口，并在边缘加一道 Cookie 访问密码，
通过验证的请求才会转发到源站（腾讯云轻量服务器上的 SparkKeep）。

请求流程：

```
浏览器 --HTTPS--> EdgeOne Makers（middleware.js 密码门）--HTTP + 源站密钥头--> 源站 Nginx /_sparkkeep/ --> SparkKeep
```

- 未登录访问页面会看到「SparkKeep 访问验证」密码页（HTTP 401）；接口和静态资源未登录时返回 401 JSON。
- 密码正确后写入登录 Cookie `sk_gate`（HttpOnly、Secure、SameSite=Lax，有效期 30 天）。
- 不使用 HTTP Basic Auth，`Authorization` 请求头留给 SparkKeep 自己使用。
- 退出登录：访问 `/__sparkkeep_gate/logout`。
- 代码里**不含**任何源站地址、代理密钥、密码或签名密钥，全部从 Makers 项目环境变量读取。

## 文件说明

| 文件 | 作用 |
| --- | --- |
| `middleware.js` | Makers 平台中间件，所有请求（包括静态文件）先经过这里 |
| `_sparkkeep_gate.js` | 密码门 + 反向代理的全部逻辑，从环境变量读取配置 |
| `edge-functions/[[default]].js` | 兜底的边缘函数（中间件未处理的请求） |
| `index.html` | 占位页；正常情况下不会显示，若看到它说明中间件没有生效 |
| `edgeone.json` | 给所有响应加 `X-Robots-Tag: noindex, nofollow` |

## 需要在 EdgeOne Makers 配置的环境变量

在 Makers 项目的「项目设置 → 环境变量」中添加：

| 变量名 | 是否必填 | 说明 |
| --- | --- | --- |
| `SPARKKEEP_ORIGIN_URL` | 必填 | 源站地址，格式 `http://<源站主机>/_sparkkeep`（末尾不要带 `/` 也可以） |
| `SPARKKEEP_ORIGIN_PROXY_KEY` | 必填 | 源站 Nginx 校验的 `X-SparkKeep-Proxy-Key` 请求头的值 |
| `SPARKKEEP_GATE_PASSWORD` | 必填 | 边缘访问密码，打开网站时在密码页输入 |
| `SPARKKEEP_COOKIE_SECRET` | 可选 | 登录 Cookie 的签名密钥（建议一串随机长字符串）。不填时由 `SPARKKEEP_GATE_PASSWORD` 通过 HMAC-SHA256 派生 |

- 缺少 `SPARKKEEP_ORIGIN_URL`、`SPARKKEEP_ORIGIN_PROXY_KEY`、`SPARKKEEP_GATE_PASSWORD` 中任意一个，
  或 `SPARKKEEP_ORIGIN_URL` 不是合法的 http/https 地址时，所有请求都会返回 **503**（`gate_not_configured`），不会放行。
- 环境变量修改后需要**重新部署**才会生效。
- 修改 `SPARKKEEP_GATE_PASSWORD` 或 `SPARKKEEP_COOKIE_SECRET` 后，之前登录的 Cookie 会失效，需要用新密码重新登录。
- 不要把这些值写进代码或提交到仓库。

## 关联 GitHub 部署

1. 在 EdgeOne Makers 控制台创建（或改造）项目时选择从 Git 仓库导入，选择仓库 `QT-7274/sparkkeep-qt` 和分支 `main`。
2. 构建配置：
   - **Root Directory（根目录）**：`makers-proxy`（边缘代理代码都在这个子目录里）。
   - **构建命令（Build Command）**：留空（纯静态文件 + 边缘函数，无需构建）。
   - **输出目录（Output Directory）**：`.`（或保持默认）。
3. 按上表配置 4 个（至少 3 个必填）环境变量，然后部署。
4. 以后修改代码推送到该分支，或修改环境变量后重新部署，即可更新线上版本。

## 本地检查（可选）

需要 Node.js 18 或更高版本：

```bash
# 不设置环境变量时应返回 503
node --input-type=module -e "import {handleGated} from './_sparkkeep_gate.js'; const r = await handleGated(new Request('https://example.com/'), {}); console.log(r.status)"
```
