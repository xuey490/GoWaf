-- 页面模板默认范例（挑战页 / 验证码页 / 等候室 / 上游 502）。
-- 规则：仅当设置为空或不存在时写入，绝不覆盖管理员自定义模板；
-- 模板均 ≤4096 字节并满足渲染挂载点要求（挑战页 id="tip"、验证码页 id="waf-captcha-core"）。

INSERT OR IGNORE INTO settings(key, value, version, updated_at) VALUES('page.challenge_html', '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全校验 · {{site}}</title>
<style>
:root{--brand:#2563eb;--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#2563eb,#60a5fa);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700;box-shadow:0 8px 20px rgba(37,99,235,.35)}
h1{margin:0 0 8px;font-size:20px;letter-spacing:.5px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.tip{margin-top:16px;font-size:12px;color:#94a3b8;font-family:ui-monospace,Consolas,monospace;min-height:18px}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">✓</div>
  <h1>正在进行安全校验</h1>
  <p>请稍候，校验通过后将自动跳转回原页面。</p>
  <p class="tip" id="tip">校验浏览器环境…</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
{{core}}
</body>
</html>', 1, CAST(strftime('%s','now') AS INTEGER)*1000);
UPDATE settings SET value = '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全校验 · {{site}}</title>
<style>
:root{--brand:#2563eb;--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#2563eb,#60a5fa);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700;box-shadow:0 8px 20px rgba(37,99,235,.35)}
h1{margin:0 0 8px;font-size:20px;letter-spacing:.5px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.tip{margin-top:16px;font-size:12px;color:#94a3b8;font-family:ui-monospace,Consolas,monospace;min-height:18px}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">✓</div>
  <h1>正在进行安全校验</h1>
  <p>请稍候，校验通过后将自动跳转回原页面。</p>
  <p class="tip" id="tip">校验浏览器环境…</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
{{core}}
</body>
</html>', version = version + 1, updated_at = CAST(strftime('%s','now') AS INTEGER)*1000 WHERE key = 'page.challenge_html' AND (value IS NULL OR value = '');

INSERT OR IGNORE INTO settings(key, value, version, updated_at) VALUES('page.captcha_html', '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全验证 · {{site}}</title>
<style>
:root{--brand:#2563eb;--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:36px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 16px;border-radius:16px;background:linear-gradient(135deg,#2563eb,#60a5fa);display:flex;align-items:center;justify-content:center;color:#fff;font-size:24px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
.err{color:#dc2626;font-size:13px;min-height:18px;margin-bottom:10px}
img{border-radius:8px;margin-bottom:12px;border:1px solid var(--line)}
input[name="a"]{font-size:18px;width:120px;text-align:center;padding:7px 8px;border:1px solid #cbd5e1;border-radius:8px;outline:none}
input[name="a"]:focus{border-color:var(--brand);box-shadow:0 0 0 3px rgba(37,99,235,.15)}
button{font-size:15px;padding:8px 22px;margin-left:10px;border:0;border-radius:8px;background:var(--brand);color:#fff;cursor:pointer}
button:hover{filter:brightness(1.05)}
.hint{margin-top:14px;color:var(--muted);font-size:12px}
.meta{margin-top:16px;padding-top:12px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">✓</div>
  <h1>请完成安全验证</h1>
  <div class="err">{{reason}}</div>
  <div id="waf-captcha-core">{{core}}</div>
  <p class="hint">请输入图片中算式的计算结果，验证通过后自动继续访问。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
</body>
</html>', 1, CAST(strftime('%s','now') AS INTEGER)*1000);
UPDATE settings SET value = '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全验证 · {{site}}</title>
<style>
:root{--brand:#2563eb;--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:36px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 16px;border-radius:16px;background:linear-gradient(135deg,#2563eb,#60a5fa);display:flex;align-items:center;justify-content:center;color:#fff;font-size:24px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
.err{color:#dc2626;font-size:13px;min-height:18px;margin-bottom:10px}
img{border-radius:8px;margin-bottom:12px;border:1px solid var(--line)}
input[name="a"]{font-size:18px;width:120px;text-align:center;padding:7px 8px;border:1px solid #cbd5e1;border-radius:8px;outline:none}
input[name="a"]:focus{border-color:var(--brand);box-shadow:0 0 0 3px rgba(37,99,235,.15)}
button{font-size:15px;padding:8px 22px;margin-left:10px;border:0;border-radius:8px;background:var(--brand);color:#fff;cursor:pointer}
button:hover{filter:brightness(1.05)}
.hint{margin-top:14px;color:var(--muted);font-size:12px}
.meta{margin-top:16px;padding-top:12px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">✓</div>
  <h1>请完成安全验证</h1>
  <div class="err">{{reason}}</div>
  <div id="waf-captcha-core">{{core}}</div>
  <p class="hint">请输入图片中算式的计算结果，验证通过后自动继续访问。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
</body>
</html>', version = version + 1, updated_at = CAST(strftime('%s','now') AS INTEGER)*1000 WHERE key = 'page.captcha_html' AND (value IS NULL OR value = '');

INSERT OR IGNORE INTO settings(key, value, version, updated_at) VALUES('page.waiting_html', '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>排队等候中 · {{site}}</title>
<style>
:root{--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#f59e0b,#fbbf24);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.tip{margin-top:14px;font-size:12px;color:#94a3b8}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">…</div>
  <h1>当前访问人数较多</h1>
  <p>您正在排队等候，页面将自动重试，请勿关闭窗口。</p>
  <p class="tip">排队期间请保持页面打开，轮到您时会自动进入。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
</body>
</html>', 1, CAST(strftime('%s','now') AS INTEGER)*1000);
UPDATE settings SET value = '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>排队等候中 · {{site}}</title>
<style>
:root{--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#dbeafe 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,440px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#f59e0b,#fbbf24);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.tip{margin-top:14px;font-size:12px;color:#94a3b8}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;justify-content:space-between;gap:8px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">…</div>
  <h1>当前访问人数较多</h1>
  <p>您正在排队等候，页面将自动重试，请勿关闭窗口。</p>
  <p class="tip">排队期间请保持页面打开，轮到您时会自动进入。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span></div>
</div>
</body>
</html>', version = version + 1, updated_at = CAST(strftime('%s','now') AS INTEGER)*1000 WHERE key = 'page.waiting_html' AND (value IS NULL OR value = '');

INSERT OR IGNORE INTO settings(key, value, version, updated_at) VALUES('page.error502_html', '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{status}} 服务暂时不可用 · {{site}}</title>
<style>
:root{--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#fee2e2 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,460px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#dc2626,#f87171);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;flex-direction:column;gap:4px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">!</div>
  <h1>{{status}} 服务暂时不可用</h1>
  <p>上游服务暂时无响应，请稍后重试。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span><span>原因：{{reason}}</span></div>
</div>
</body>
</html>', 1, CAST(strftime('%s','now') AS INTEGER)*1000);
UPDATE settings SET value = '<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{status}} 服务暂时不可用 · {{site}}</title>
<style>
:root{--ink:#0f172a;--muted:#64748b;--line:#e2e8f0;--bg:#eef2f7}
*{box-sizing:border-box}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;color:var(--ink);background:radial-gradient(900px 480px at 50% -10%,#fee2e2 0%,var(--bg) 60%,#e2e8f0 100%)}
.card{width:min(92vw,460px);background:#fff;border:1px solid var(--line);border-radius:18px;padding:38px 34px;text-align:center;box-shadow:0 18px 50px rgba(15,23,42,.12)}
.badge{width:56px;height:56px;margin:0 auto 18px;border-radius:16px;background:linear-gradient(135deg,#dc2626,#f87171);display:flex;align-items:center;justify-content:center;color:#fff;font-size:26px;font-weight:700}
h1{margin:0 0 10px;font-size:20px}
p{margin:0;color:var(--muted);font-size:14px;line-height:1.7}
.meta{margin-top:18px;padding-top:14px;border-top:1px dashed var(--line);font-size:12px;color:#94a3b8;display:flex;flex-direction:column;gap:4px}
</style>
</head>
<body>
<div class="card">
  <div class="badge">!</div>
  <h1>{{status}} 服务暂时不可用</h1>
  <p>上游服务暂时无响应，请稍后重试。</p>
  <div class="meta"><span>站点：{{site}}</span><span>请求：{{reqid}}</span><span>原因：{{reason}}</span></div>
</div>
</body>
</html>', version = version + 1, updated_at = CAST(strftime('%s','now') AS INTEGER)*1000 WHERE key = 'page.error502_html' AND (value IS NULL OR value = '');

