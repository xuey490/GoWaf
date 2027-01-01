# OpenResty + lua-resty-http：把 GoWAF /detect 挂在 access 阶段（含请求体检测）。
FROM openresty/openresty:alpine-fat
RUN opm get pintsized/lua-resty-http
COPY nginx.conf /usr/local/openresty/nginx/conf/nginx.conf
COPY waf_detect.lua /etc/nginx/waf_detect.lua
EXPOSE 80
