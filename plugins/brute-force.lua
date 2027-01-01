-- brute-force：登录路径 60 秒内 10 次 401/403 → 封禁 30 分钟。
-- 权限：log,ban。路径匹配 login/signin，可按业务调整。
if event.status ~= 401 and event.status ~= 403 then return end
if event.client_ip == "" then return end
local p = string.lower(event.path or "")
if not string.find(p, "login", 1, true) and not string.find(p, "signin", 1, true) then return end
local n = waf.kv_incr("bf:" .. event.client_ip, 60)
if n >= 10 then
  local ok, err = waf.ban(event.client_ip, 1800, "plugin:brute-force login failures")
  if ok then
    waf.log("warn", "banned " .. event.client_ip .. " for brute force (" .. n .. " fails/min)")
    waf.kv_del("bf:" .. event.client_ip)
  else
    waf.log("error", "ban failed: " .. tostring(err))
  end
end
