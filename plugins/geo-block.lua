-- geo-block：命中指定国家代码的请求直接封禁（示例清单仅含 KP，按需增减）。
-- 权限：log,ban。事件 country 来自离线 IP 归属地库（ISO 3166-1 alpha-2）。
local blocked = { KP = true }
local c = string.upper(event.country or "")
if c == "" or not blocked[c] then return end
local ok, err = waf.ban(event.client_ip, 3600, "plugin:geo-block " .. c)
if ok then
  waf.log("info", "geo-ban " .. event.client_ip .. " country=" .. c)
else
  waf.log("error", "geo-ban failed: " .. tostring(err))
end
