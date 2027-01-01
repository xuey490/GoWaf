-- rate-anomaly：同一 IP 每分钟事件数超过 300 → 封禁 10 分钟（请求洪峰兜底）。
-- 权限：log,ban。注意事件按采样率落库，实际阈值请结合站点流量调整。
local n = waf.kv_incr("rpm:" .. event.client_ip, 60)
if n == 300 then
  local ok, err = waf.ban(event.client_ip, 600, "plugin:rate-anomaly >300 events/min")
  if ok then
    waf.log("warn", "rate anomaly ban " .. event.client_ip)
  else
    waf.log("error", "rate-anomaly ban failed: " .. tostring(err))
  end
end
