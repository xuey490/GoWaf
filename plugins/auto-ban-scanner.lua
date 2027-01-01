-- auto-ban-scanner：同一 IP 10 分钟内 5 次高危拦截（score>=60 且 block/ban）→ 封禁 1 小时。
-- 权限：log,ban。窗口计数用进程内 KV（重启清零），不阻塞数据面。
if event.action ~= "block" and event.action ~= "ban" then return end
if event.score < 60 then return end
if event.client_ip == "" then return end
local key = "hi:" .. event.client_ip
local n = waf.kv_incr(key, 600)
if n >= 5 then
  local ok, err = waf.ban(event.client_ip, 3600, "plugin:auto-ban-scanner repeated high-risk blocks")
  if ok then
    waf.log("warn", "banned " .. event.client_ip .. " after " .. n .. " high-risk blocks")
    waf.kv_del(key)
  else
    waf.log("error", "ban failed: " .. tostring(err))
  end
end
