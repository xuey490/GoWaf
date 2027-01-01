package edge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"gowaf/internal/guard"
	"gowaf/internal/runtime"
)

// newRequestID 生成 16 位十六进制请求 ID，用于日志/响应头/面板串联。
// 返回 string：8 字节随机数的十六进制编码（16 字符）；随机源失败时退化为纳秒
// 时间戳的 16 位十六进制表示，保证 ID 始终可用。
func newRequestID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// blockPage 返回拦截页 HTML。不暴露具体规则，避免帮攻击者调 payload。
// 参数 status：HTTP 状态码（大字显示）；参数 text：提示文案（HTML 转义后输出）；
// 参数 reqID：请求 ID（供用户反馈误报时定位日志）。
// 返回 string：完整 HTML 页面文本，由调用方自行写出。
func blockPage(status int, text, reqID string) string {
	return `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + fmt.Sprint(status) + ` 请求被拦截</title>
<style>
body{font-family:-apple-system,"PingFang SC","Microsoft YaHei",sans-serif;background:#F6F8FB;
color:#334155;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.box{background:#fff;border:1px solid #E5E9F2;border-radius:12px;padding:40px 48px;text-align:center;
max-width:460px;box-shadow:0 4px 24px rgba(15,23,42,.06)}
.code{font-size:44px;font-weight:700;color:#DC2626;margin:0 0 8px}
h1{font-size:20px;margin:0 0 12px}
p{color:#64748B;margin:0 0 4px;font-size:14px}
.rid{margin-top:16px;font-size:12px;color:#94A3B8;font-family:ui-monospace,Menlo,monospace}
</style></head><body><div class="box">
<div class="code">` + fmt.Sprint(status) + `</div>
<h1>请求被安全策略拦截</h1>
<p>` + html.EscapeString(text) + `</p>
<p>如果这是误报，请把下方请求 ID 提供给管理员。</p>
<div class="rid">Request ID: ` + html.EscapeString(reqID) + `</div>
</div></body></html>`
}

// noStore 禁止浏览器与 CDN 缓存安全相关响应。
//
// 挑战页里带着目标地址，拦截页里带着请求 ID，两者都是按请求动态生成的。
// 站点前面挂了 CDN（Cloudflare 的 Cache Everything 规则会把 403 一起缓存）时，
// 少了这个头就会有「一次 403 被缓存、之后所有访客都拿到同一份挑战页」的问题，
// 表现是页面永远卡在校验中，或者正常用户莫名被拦。
// 参数 w：响应写出器，直接写入 Cache-Control/Pragma/Expires 三个响应头。
// 返回值无。
func noStore(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	// CDN-Cache-Control 是 Cloudflare 等 CDN 单独识别的缓存指令：
	// 站点若开了 Cache Everything，普通 Cache-Control 会被边缘规则覆盖。
	// 一旦挑战页被缓存，后面所有访客都会拿到同一份「校验中」的副本；
	// 拦截页被缓存则更糟——正常用户会莫名看到别人的 403。
	h.Set("CDN-Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Expires", "0")
	// 校验页是 403 状态码，别让搜索引擎把「校验中」当成站点内容收录。
	h.Set("X-Robots-Tag", "noindex, nofollow")
}

// challengePassed 判断是否已通过人机校验。
// 参数 w：响应写出器（当前实现未使用，保留以备扩展）；参数 r：客户端请求；
// 参数 ip：客户端 IP（通行证与其绑定，换 IP 即失效）。
// 返回 bool：请求携带有效挑战 Cookie 且签名校验通过返回 true，否则 false。
func (h *Handler) challengePassed(w http.ResponseWriter, r *http.Request, ip netip.Addr) bool {
	ck, err := r.Cookie(h.rt.Chall.CookieName())
	if err != nil || ck.Value == "" {
		return false
	}
	return h.rt.Chall.Verify(ck.Value, ip.String(), time.Now())
}

// serveChallenge 返回挑战页。
//
// 挑战分两层，对用户都是「无感」的：
//  1. 页面必须能执行 JS —— 不跑 JS 的爬虫/扫描器拿不到通行证；
//  2. 页面要算出一道轻量工作量证明（SHA-256 前导零），服务端才签发通行证。
//
// 第 2 层是这次补上的关键：原实现只校验一个固定的 X-WAF-JS 请求头，
// 任何脚本加一行 header 就能拿到 30 分钟的通行证，等于没有校验。
// 现在令牌由服务端按 IP + 过期时间 + 难度签名，客户端必须真的算出答案。
// 参数 w：响应写出器；参数 r：客户端请求；参数 ip：客户端 IP。
// 返回值无：命中通行证路径时交给 issuePass 校验令牌，否则写出挑战页。
func (h *Handler) serveChallenge(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	if r.URL.Path == h.rt.Chall.PassPath() {
		h.issuePass(w, r, ip)
		return
	}

	token := h.rt.Chall.ChallengeToken(ip.String(), time.Now(), guard.ChallengePoWBits)
	// 令牌与目标地址都要放进 <script> 里的 JS 字符串：用 JSON 编码而不是 HTML 转义，
	// 否则 URL 里的 & 会被转成 &amp; 导致跳转地址错乱；再把 "</" 写成 "<\/"
	// 防止请求路径里带 </script> 提前闭合脚本块（XSS）。
	tokenJS := scriptString(token)
	targetJS := scriptString(r.URL.RequestURI())
	passJS := scriptString(h.rt.Chall.PassPath())

	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, h.challengePage(w, r, tokenJS, targetJS, passJS))
}

// challengeShellHTML 挑战页内置外壳：标题/说明/样式与进度挂载点（id="tip"）。
// {{core}} 处在组装时替换为固定功能脚本段。整段外壳可被 page.challenge_html
// 自定义模板替换（见 challengePage）。
const challengeShellHTML = `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>安全校验</title>
<style>
body{font-family:-apple-system,"PingFang SC",sans-serif;background:#F6F8FB;color:#334155;
display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.box{background:#fff;border:1px solid #E5E9F2;border-radius:12px;padding:40px 48px;
text-align:center;max-width:440px;box-shadow:0 4px 24px rgba(15,23,42,.06)}
h1{font-size:18px;margin:0 0 10px}p{color:#64748B;font-size:14px;margin:0}
.spin{width:28px;height:28px;border:3px solid #E5E9F2;border-top-color:#2563EB;
border-radius:50%;margin:0 auto 18px;animation:s .8s linear infinite}
.tip{margin-top:10px;font-size:12px;color:#94A3B8}
@keyframes s{to{transform:rotate(360deg)}}
</style></head><body><div class="box">
<div class="spin"></div>
<h1>正在进行安全校验</h1>
<p>请稍候，页面会自动跳转。</p>
<p class="tip" id="tip">校验浏览器环境…</p>
<noscript><p class="tip">当前浏览器禁用了 JavaScript，无法完成校验。</p></noscript>
</div>
{{core}}
</body></html>`

// challengeCore 返回挑战页固定功能脚本段——这是不可被模板覆盖的安全边界：
// PoW 计算、环境信号采集与换证跳转全部在这段脚本里完成；令牌/目标地址经
// scriptString（JSON 编码 + "</" 转义）注入脚本字面量，自定义外壳模板的
// 任何内容都进不了脚本上下文，也不可能替换脚本本身。
// 参数 tokenJS/targetJS/passJS：已编码的挑战令牌、跳转地址与换证路径。
// 返回 string：完整 <script> 功能段。
func challengeCore(tokenJS, targetJS, passJS string) string {
	return `<script data-cfasync="false">
(function(){
  var to=` + string(targetJS) + `, tok=` + string(tokenJS) + `, pass=` + string(passJS) + `, bits=` + strconv.Itoa(guard.ChallengePoWBits) + `;
  var tip=document.getElementById("tip");
  function rrot(x,n){return (x>>>n)|(x<<(32-n));}

  // 纯 JS 版 SHA-256：HTTPS/localhost 之外没有 crypto.subtle（非安全上下文），
  // 只依赖 crypto.subtle 会让纯 HTTP 部署的站点永远过不了校验，所以必须留兜底。
  function sha256hex(ascii){
    var K=[0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
    0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
    0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
    0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
    0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
    0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
    0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
    0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2];
    var H=[0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19];
    var bytes=[],i,c;
    for(i=0;i<ascii.length;i++){
      c=ascii.charCodeAt(i);
      if(c<128)bytes.push(c);
      else if(c<2048)bytes.push(192|(c>>6),128|(c&63));
      else bytes.push(224|(c>>12),128|((c>>6)&63),128|(c&63));
    }
    var bitLen=bytes.length*8;
    bytes.push(0x80);
    while(bytes.length%64!==56)bytes.push(0);
    bytes.push(0,0,0,0,(bitLen>>>24)&255,(bitLen>>>16)&255,(bitLen>>>8)&255,bitLen&255);
    var w=new Array(64);
    for(var off=0;off<bytes.length;off+=64){
      for(i=0;i<16;i++)w[i]=(bytes[off+i*4]<<24)|(bytes[off+i*4+1]<<16)|(bytes[off+i*4+2]<<8)|bytes[off+i*4+3];
      for(i=16;i<64;i++){
        var s0=rrot(w[i-15],7)^rrot(w[i-15],18)^(w[i-15]>>>3);
        var s1=rrot(w[i-2],17)^rrot(w[i-2],19)^(w[i-2]>>>10);
        w[i]=(w[i-16]+s0+w[i-7]+s1)|0;
      }
      var a=H[0],b=H[1],cc=H[2],d=H[3],e=H[4],f=H[5],g=H[6],hh=H[7];
      for(i=0;i<64;i++){
        var S1=rrot(e,6)^rrot(e,11)^rrot(e,25);
        var ch=(e&f)^((~e)&g);
        var t1=(hh+S1+ch+K[i]+w[i])|0;
        var S0=rrot(a,2)^rrot(a,13)^rrot(a,22);
        var mj=(a&b)^(a&cc)^(b&cc);
        var t2=(S0+mj)|0;
        hh=g;g=f;f=e;e=(d+t1)|0;d=cc;cc=b;b=a;a=(t1+t2)|0;
      }
      H[0]=(H[0]+a)|0;H[1]=(H[1]+b)|0;H[2]=(H[2]+cc)|0;H[3]=(H[3]+d)|0;
      H[4]=(H[4]+e)|0;H[5]=(H[5]+f)|0;H[6]=(H[6]+g)|0;H[7]=(H[7]+hh)|0;
    }
    var out="";
    for(i=0;i<8;i++)out+=("00000000"+(H[i]>>>0).toString(16)).slice(-8);
    return out;
  }

  function zerosOf(hex){
    var z=0;
    for(var i=0;i<hex.length;i+=2){
      var b=parseInt(hex.substr(i,2),16);
      if(b===0){z+=8;continue;}
      z+=Math.clz32(b)-24;
      break;
    }
    return z;
  }

  // 直接跑纯 JS 哈希：crypto.subtle 是异步 API，逐次调用有固定开销，
  // 16 位难度下反而比同步循环慢好几倍；纯 JS 在主流浏览器约 20 万次/秒，
  // 平均 6.5 万次（约 0.3 秒）就能出解，且不依赖 HTTPS 安全上下文。
  // 行为信号采集（v1.7）：键鼠/触摸/滚动交互统计，换证时随环境信号一并上报。
  var beh={m:0,d:0,k:0,c:0,s:0,lx:null,ly:null};
  function onMove(x,y){beh.m++;if(beh.lx!==null){beh.d+=Math.abs(x-beh.lx)+Math.abs(y-beh.ly);}beh.lx=x;beh.ly=y;}
  document.addEventListener("pointermove",function(e){onMove(e.clientX,e.clientY);},{passive:true});
  document.addEventListener("mousemove",function(e){if(!window.PointerEvent){onMove(e.clientX,e.clientY);}},{passive:true});
  document.addEventListener("keydown",function(){beh.k++;},{passive:true});
  document.addEventListener("pointerdown",function(){beh.c++;},{passive:true});
  document.addEventListener("touchstart",function(){beh.c++;},{passive:true});
  document.addEventListener("scroll",function(){beh.s++;},{passive:true});

  var counter=0, maxCounter=8000000;
  function work(){
    var end=Math.min(counter+2048,maxCounter);
    for(;counter<end;counter++){
      if(zerosOf(sha256hex(tok+"|"+counter))>=bits){ finish(counter); return; }
    }
    if(counter>=maxCounter){ tip.textContent="校验未通过，正在重试…"; setTimeout(function(){location.reload();},800); return; }
    tip.textContent="校验浏览器环境…  "+Math.min(99,Math.round(counter/65536*100))+"%";
    setTimeout(work,0);
  }

  // 算出答案后换取通行证：服务端校验令牌 + 答案 + 环境信号，通过则
  // Set-Cookie 并可跳回原地址。返回 204 表示通过；返回 200 HTML 表示
  // 环境校验失败且配置了验证码降级——整体替换文档展示验证表单。
  function finish(c){
    tip.textContent="校验通过，正在跳转…";
    fetch(pass+"?t="+encodeURIComponent(tok)+"&c="+c+"&e="+encodeURIComponent(envReport())+"&to="+encodeURIComponent(to),{
      headers:{"X-WAF-JS":"1"},credentials:"same-origin",cache:"no-store"
    }).then(function(r){
      if(!r.ok) throw new Error("pass failed");
      if(r.status===204){ location.replace(to); return; }
      return r.text().then(function(html){
        document.open();document.write(html);document.close();
      });
    }).catch(function(){
      setTimeout(function(){location.reload();},1200);
    });
  }

  work();

  // 收集浏览器环境信号：navigator/WebGL/屏幕/时区/页面耗时，换证时随请求
  // 上报，服务端做结构合理性校验（guard.CheckEnvSignal）+ 最小耗时校验。
  // 真实浏览器无感填全；headless 自动化要么 webdriver=true 要么缺字段。
  function envReport(){
    var w={wd:(navigator.webdriver===true),hc:navigator.hardwareConcurrency||0,
      sc:(screen.width||0)+"x"+(screen.height||0),tz:"",ln:"",
      pl:navigator.plugins?navigator.plugins.length:-1,
      wgl:"",pt:Math.round(performance.now()||0)};
    try{w.ln=(navigator.languages||[navigator.language||""]).join(",");}catch(e){}
    try{w.tz=Intl.DateTimeFormat().resolvedOptions().timeZone||"unk";}catch(e){w.tz="unk";}
    try{var c=document.createElement("canvas");var x=c.getContext("webgl")||c.getContext("experimental-webgl");
      if(x){var db=x.getExtension("WEBGL_debug_renderer_info");
        w.wgl=db?(String(x.getParameter(db.UNMASKED_VENDOR_WEBGL))+"/"+String(x.getParameter(db.UNMASKED_RENDERER_WEBGL))).slice(0,150)
               :String(x.getParameter(x.VENDOR)).slice(0,150);
      }else{w.wgl="disabled";}}catch(e){w.wgl="blocked";}
    w.bm=beh.m;w.bd=Math.round(beh.d);w.bk=beh.k;w.bc=beh.c;w.bs=beh.s;
    try{return btoa(unescape(encodeURIComponent(JSON.stringify(w))));}catch(e){return "";}
  }
})();
</script></body></html>`
}

// challengePage 组装挑战页：外壳可被 page.challenge_html（KeyPageChallengeHTML）
// 自定义模板替换，固定脚本段由 challengeCore 拼接、永远内置。
// 安全边界与回退规则：自定义模板只替换外壳文本（占位符全 HTML 转义）；
// 模板为空、超 4096 字节、渲染异常或缺失必要挂载点（脚本要往 id="tip" 写
// 校验进度，缺失即页面卡死）时，整体回退内置页。
// 参数 w：响应写出器（读回早前写入的 X-Request-ID）；参数 r：客户端请求；
// 参数 tokenJS/targetJS/passJS：已编码的脚本注入值。
// 返回 string：完整挑战页 HTML。
func (h *Handler) challengePage(w http.ResponseWriter, r *http.Request, tokenJS, targetJS, passJS string) string {
	core := challengeCore(tokenJS, targetJS, passJS)
	builtin := strings.Replace(challengeShellHTML, coreMarker, core, 1)
	tmpl := h.rt.Setting(runtime.KeyPageChallengeHTML, "")
	if tmpl == "" {
		return builtin
	}
	out := renderTemplatedPage(tmpl, "", http.StatusForbidden, "正在进行安全校验，请稍候。",
		w.Header().Get("X-Request-ID"), r.Host)
	if out == "" || !hasNodeID(out, "tip") {
		return builtin // 模板非法或缺进度挂载点：fail-open 回内置页
	}
	return injectCore(out, core, builtin)
}

// maxCustomPageBytes 自定义页面模板的体积上限（与站点拦截页 4096 上限一致）：
// 超限一律 fail-open 回内置页，防止超长模板拖垮数据面响应。
const maxCustomPageBytes = 4096

// coreMarker 动态页外壳模板的功能段挂载标记：组装时替换为固定功能段
// （PoW 脚本 / 验证码表单）。外壳缺失标记时尝试插到 </body> 之前。
const coreMarker = "{{core}}"

// renderTemplatedPage 统一页面模板渲染入口（page.*_html 设置模板的唯一出口）：
// 模板为空或超体积上限时返回 fallback（空串表示调用方自行回退内置页）；
// 占位符 {{status}}/{{reason}}/{{reqid}}/{{site}}，除 status 外全部 HTML 转义
// （复用 renderBlockPage 的替换逻辑）；渲染过程 panic 或结果为空时同样
// fail-open 返回 fallback，保证任何坏模板都拦不住响应本身。
// 参数 tmpl：模板原文；参数 fallback：失败回退值；参数 status：HTTP 状态码；
// 参数 text：提示文案；参数 reqID：请求 ID；参数 site：站点名。
// 返回 string：渲染结果（失败返回 fallback）。
func renderTemplatedPage(tmpl, fallback string, status int, text, reqID, site string) (out string) {
	if tmpl == "" || len(tmpl) > maxCustomPageBytes {
		return fallback
	}
	defer func() {
		if r := recover(); r != nil || out == "" {
			out = fallback
		}
	}()
	return renderBlockPage(tmpl, status, text, reqID, site)
}

// hasNodeID 检查 HTML 是否包含指定 id 的元素节点（兼容双引号/单引号/无引号）。
// 用于动态页外壳的必要挂载点校验：缺节点就回退内置页，避免功能脚本/表单
// 找不到容器而卡死。
// 参数 htmlText：待检查的 HTML 文本；参数 id：元素 id。
// 返回 bool：包含该 id 的节点时 true。
func hasNodeID(htmlText, id string) bool {
	for _, q := range []string{`id="` + id + `"`, `id='` + id + `'`, `id=` + id} {
		if strings.Contains(htmlText, q) {
			return true
		}
	}
	return false
}

// injectCore 把固定功能段（脚本/表单）接进自定义外壳：
//  1. 外壳写了 {{core}} 标记 → 原位替换；
//  2. 否则插到 </body> 之前（必要容器节点已校验存在，模板作者少写一个标记
//     不至于翻车，功能段在样式盒外仍可用）；
//  3. 连 </body> 都没有 → 回退内置页。
//
// 参数 out：渲染后的自定义外壳；参数 core：固定功能段；参数 builtin：内置整页。
// 返回 string：最终页面 HTML。
func injectCore(out, core, builtin string) string {
	if strings.Contains(out, coreMarker) {
		return strings.Replace(out, coreMarker, core, 1)
	}
	lower := strings.ToLower(out)
	if i := strings.LastIndex(lower, "</body>"); i >= 0 {
		return out[:i] + core + out[i:]
	}
	return builtin
}

// scriptString 把任意字符串编码成可安全嵌入 <script> 的 JSON 字面量。
// 参数 v：待编码字符串；返回 string：带引号的 JSON 文本，"</" 已转义为 "<\/"。
func scriptString(v string) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return strings.ReplaceAll(string(b), "</", "<\\/")
}

// issuePass 验完工作量证明后下发通行证并跳回原地址。
//
// 令牌 t 与答案 c 都来自挑战页：t 是服务端签名的挑战令牌，c 是客户端算出的计数器。
// 只带 X-WAF-JS 头、没有合法令牌与答案的请求一律拒绝——原实现正是在这里
// 无条件签发通行证，等于「加一行请求头就过校验」。
//
// v1.6.0 起校验分三层：
//  1. PoW：令牌签名 + 计数器前导零（既有逻辑）；
//  2. 环境信号：navigator/WebGL/屏幕/时区的结构合理性（guard.CheckEnvSignal）；
//  3. 最小耗时：令牌签发到换证的真实耗时，脚本微秒级解 PoW 在此暴露。
//
// 2、3 可经 guard.challenge.env_check / min_elapsed_ms 关闭或调整。
// 参数 w：响应写出器；参数 r：客户端请求；参数 ip：客户端 IP（签发时绑定，校验时比对）。
// 返回值无：校验通过则签发通行证 Cookie（HttpOnly，30 分钟有效），JS 请求返回 204；
// 普通请求 302 跳回 ?to= 指定的站内路径；校验失败返回 403 提示页。
func (h *Handler) issuePass(w http.ResponseWriter, r *http.Request, ip netip.Addr) {
	challenge := r.URL.Query().Get("t")
	counter, err := strconv.ParseUint(r.URL.Query().Get("c"), 10, 64)
	if challenge == "" || err != nil || !h.rt.Chall.VerifyPoW(challenge, ip.String(), counter, time.Now()) {
		h.rejectPass(w, "人机校验未通过（校验令牌缺失、过期或答案不正确），请刷新页面重试。")
		return
	}
	// 环境信号 + 最小耗时校验：环境校验失败或耗时过短即脚本特征。
	// 处置走降级链（guard.challenge.chain）：链含 captcha 时把验证码页
	// 返回给挑战页 JS（JS 收到 HTML 内容会整体替换文档，真人看到表单，
	// 无 JS 环境拿不到）；否则按原行为直接拒绝。
	if h.rt.SettingBool(runtime.KeyChallEnvCheck, true) {
		if !guard.CheckEnvSignal(r.URL.Query().Get("e")) {
			h.chainFallback(w, r, ip, "人机校验未通过（浏览器环境校验失败），请完成下方验证后继续。")
			return
		}
	}
	if h.rt.SettingBool(runtime.KeyChallBehavior, true) {
		if !guard.CheckBehaviorSignal(r.URL.Query().Get("e")) {
			h.chainFallback(w, r, ip, "人机校验未通过（行为特征异常），请完成下方验证后继续。")
			return
		}
	}
	if minMs := h.rt.SettingInt(runtime.KeyChallMinElapsed, 500); minMs > 0 {
		issuedAt, ok := guard.PowIssuedAt(challenge)
		if !ok || time.Now().UnixMilli()-issuedAt < int64(minMs) {
			h.chainFallback(w, r, ip, "人机校验未通过（校验耗时异常），请完成下方验证后继续。")
			return
		}
	}
	token := h.rt.Chall.Sign(ip.String(), time.Now())
	// 下发通行证的响应必须不缓存：缓存住了别人就能复用这张 Cookie。
	noStore(w)
	http.SetCookie(w, &http.Cookie{
		Name:     h.rt.Chall.CookieName(),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   1800,
	})
	if r.Header.Get("X-WAF-JS") == "1" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	to := r.URL.Query().Get("to")
	if to == "" || !strings.HasPrefix(to, "/") {
		to = "/"
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// rejectPass 换证失败的统一 403 响应。
// 参数 w：响应写出器；msg：可直接展示给访客的原因说明。
// 返回值无。
func (h *Handler) rejectPass(w http.ResponseWriter, msg string) {
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, blockPage(http.StatusForbidden, msg, newRequestID()))
}

// chainFallback 环境校验失败后的降级链处置。
// 链含 captcha：直接返回验证码挑战页（200，供挑战页 JS 整体替换文档）；
// 否则维持原行为返回 403 拦截页。
// 参数 w：响应写出器；参数 r：客户端请求（取 ?to= 跳回地址）；
// 参数 ip：客户端 IP；参数 msg：链未含验证码时的拒绝文案。
func (h *Handler) chainFallback(w http.ResponseWriter, r *http.Request, ip netip.Addr, msg string) {
	if hasCaptcha, _ := challengeChain(h.rt.Setting(runtime.KeyChallChain, "pow")); hasCaptcha {
		h.serveCaptchaPage(w, r, ip, "请完成下方验证后继续访问。")
		return
	}
	h.rejectPass(w, msg)
}
