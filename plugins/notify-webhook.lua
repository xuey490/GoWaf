-- notify-webhook：高危拦截事件外发 JSON Webhook（飞书/钉钉/通用网关均可）。
-- 权限：log,http；http_hosts 必须包含 WEBHOOK_URL 的主机名（精确或 *.suffix）。
-- 使用前把 WEBHOOK_URL 改成你的真实地址，并在插件配置里填 http_hosts。
local WEBHOOK_URL = "https://hooks.example.com/gowaf"
if event.action ~= "block" then return end
if event.score < 60 then return end
local body = '{"title":"GoWAF 高危拦截","text":"ip=' .. waf.json_escape(event.client_ip)
  .. ' site=' .. waf.json_escape(event.site)
  .. ' method=' .. waf.json_escape(event.method)
  .. ' path=' .. waf.json_escape(event.path)
  .. ' score=' .. tostring(event.score)
  .. ' req_id=' .. waf.json_escape(event.req_id) .. '"}'
local resp, status, err = waf.http_post(WEBHOOK_URL, body, { ["Content-Type"] = "application/json" })
if err then
  waf.log("error", "webhook failed: " .. tostring(err))
else
  waf.log("info", "webhook sent status=" .. tostring(status) .. " bytes=" .. tostring(#resp))
end
