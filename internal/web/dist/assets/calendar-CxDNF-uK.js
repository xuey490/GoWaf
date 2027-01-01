import{i as e}from"./rolldown-runtime-COiEfhsA.js";import{at as t,c as n,ct as r,dt as i,ft as a,g as o,i as s,it as c,l,st as u,w as d,y as f}from"./resolve-slot-D0ESJhJD.js";import{n as p}from"./use-rtl-B41EZXdW.js";import{n as m}from"./replaceable-CG1Qs4lR.js";import{Et as h,Gt as g,S as _,St as v,V as y,Vt as b,W as x,Wt as S,_t as C,at as w,b as T,d as E,dt as D,f as O,h as k,i as A,m as j,p as M,y as N}from"./runtime-core.esm-bundler-B5qSvmKr.js";import{s as P}from"./runtime-dom.esm-bundler-B3Pl3ttw.js";import{t as F}from"./use-locale-JKfGS3H1.js";import{g as I,t as L}from"./Modal-BgtV8YUs.js";import{t as R}from"./use-merged-state-KQOIh2IK.js";import{t as z}from"./Button-DUNxlS0h.js";import{i as B,t as V}from"./FormItem-BAj_XuOv.js";import{t as H}from"./Input-ByrqO_2o.js";import{t as U}from"./ButtonGroup-CVcZGkNA.js";import{t as W}from"./ChevronLeft-Bb8WFTYP.js";import{t as G}from"./ChevronRight-CSGCWNSb.js";import{a as K,c as q,i as J,l as Y,o as X,r as Z,s as Q,t as ee}from"./DatePicker-Ds9QkwJM.js";import{n as te,t as ne}from"./RadioGroup-C6GxtrOP.js";import{a as re}from"./index-Tj5qhXK0.js";import{t as ie}from"./_plugin-vue_export-helper-BDNMzG2s.js";var ae=c([t(`calendar`,`
 line-height: var(--n-line-height);
 font-size: var(--n-font-size);
 color: var(--n-text-color);
 height: 720px;
 display: flex;
 flex-direction: column;
 `,[t(`calendar-prev-btn`,`
 cursor: pointer;
 `),t(`calendar-next-btn`,`
 cursor: pointer;
 `),t(`calendar-header`,`
 display: flex;
 align-items: center;
 line-height: 1;
 font-size: var(--n-title-font-size);
 padding: 0 0 18px 0;
 justify-content: space-between;
 `,[u(`title`,`
 color: var(--n-title-text-color);
 font-weight: var(--n-title-font-weight);
 transition: color .3s var(--n-bezier);
 `),u(`extra`,`
 display: flex;
 align-items: center;
 `)]),t(`calendar-dates`,`
 display: grid;
 grid-template-columns: repeat(7, minmax(0, 1fr));
 grid-auto-rows: 1fr;
 border-radius: var(--n-border-radius);
 flex: 1;
 border-top: 1px solid;
 border-left: 1px solid;
 border-color: var(--n-border-color);
 transition: border-color .3s var(--n-bezier);
 `),t(`calendar-cell`,`
 box-sizing: border-box;
 padding: 10px;
 border-right: 1px solid;
 border-bottom: 1px solid;
 border-color: var(--n-border-color);
 cursor: pointer;
 position: relative;
 transition:
 color .3s var(--n-bezier),
 border-color .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 `,[c(`&:nth-child(7)`,`
 border-top-right-radius: var(--n-border-radius);
 `),c(`&:nth-last-child(7)`,`
 border-bottom-left-radius: var(--n-border-radius);
 `),c(`&:last-child`,`
 border-bottom-right-radius: var(--n-border-radius);
 `),c(`&:hover`,`
 background-color: var(--n-cell-color-hover);
 `),u(`bar`,`
 position: absolute;
 left: 0;
 right: 0;
 bottom: -1px;
 height: 3px;
 background-color: #0000;
 transition: background-color .3s var(--n-bezier);
 `),r(`selected`,[u(`bar`,`
 background-color: var(--n-bar-color);
 `)]),t(`calendar-date`,`
 transition:
 color .3s var(--n-bezier),
 border-color .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 color: var(--n-text-color);
 `,[u(`date`,`
 color: var(--n-text-color);
 `)]),r(`disabled, other-month`,`
 color: var(--n-day-text-color);
 `,[t(`calendar-date`,[u(`date`,`
 color: var(--n-day-text-color);
 `)])]),r(`disabled`,`
 cursor: not-allowed;
 `),r(`current`,[t(`calendar-date`,[u(`date`,`
 color: var(--n-date-text-color-current);
 background-color: var(--n-date-color-current);
 `)])]),t(`calendar-date`,`
 position: relative;
 line-height: 1;
 display: flex;
 align-items: center;
 height: 1em;
 justify-content: space-between;
 padding-bottom: .75em;
 `,[u(`date`,`
 border-radius: 50%;
 display: flex;
 align-items: center;
 justify-content: center;
 margin-left: -0.4em;
 width: 1.8em;
 height: 1.8em;
 transition:
 color .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 `),u(`day`,`
 color: var(--n-day-text-color);
 transition: color .3s var(--n-bezier);
 `)])])]),i(t(`calendar`,[t(`calendar-dates`,`
 border-color: var(--n-border-color-modal);
 `),t(`calendar-cell`,`
 border-color: var(--n-border-color-modal);
 `,[c(`&:hover`,`
 background-color: var(--n-cell-color-hover-modal);
 `)])])),a(t(`calendar`,[t(`calendar-dates`,`
 border-color: var(--n-border-color-popover);
 `),t(`calendar-cell`,`
 border-color: var(--n-border-color-popover);
 `,[c(`&:hover`,`
 background-color: var(--n-cell-color-hover-popover);
 `)])]))]),oe=[`title`],se=[`onClick`],ce=[`title`],le={...n.props,isDateDisabled:Function,value:Number,defaultValue:{type:Number,default:null},onPanelChange:Function,"onUpdate:value":[Function,Array],onUpdateValue:[Function,Array]},ue=_({name:`Calendar`,props:le,slots:Object,setup(e){let{mergedClsPrefixRef:t,inlineThemeDisabled:r}=d(e),i=n(`Calendar`,`-calendar`,ae,I,e,t),{localeRef:a,dateLocaleRef:o}=F(`DatePicker`),s=Date.now(),c=C(Q(e.defaultValue??s).valueOf()),u=C(e.defaultValue||null),f=R(v(e,`value`),u);function m(t,n){let{onUpdateValue:r,"onUpdate:value":i}=e;r&&p(r,t,n),i&&p(i,t,n),u.value=t}function h(){let t=Y(c.value,-1).valueOf();c.value=t,e.onPanelChange?.({year:J(t),month:K(t)+1})}function g(){let t=Y(c.value,1).valueOf();c.value=t,e.onPanelChange?.({year:J(t),month:K(t)+1})}function _(){let{value:t}=c,n=J(t),r=K(t),i=Q(s).valueOf();c.value=i;let a=J(i),o=K(i);(n!==a||r!==o)&&e.onPanelChange?.({year:a,month:o+1})}let y=E(()=>{let{common:{cubicBezierEaseInOut:e},self:{borderColor:t,borderColorModal:n,borderColorPopover:r,borderRadius:a,titleFontSize:o,textColor:s,titleFontWeight:c,titleTextColor:l,dayTextColor:u,fontSize:d,lineHeight:f,dateColorCurrent:p,dateTextColorCurrent:m,cellColorHover:h,cellColor:g,cellColorModal:_,barColor:v,cellColorPopover:y,cellColorHoverModal:b,cellColorHoverPopover:x}}=i.value;return{"--n-bezier":e,"--n-border-color":t,"--n-border-color-modal":n,"--n-border-color-popover":r,"--n-border-radius":a,"--n-text-color":s,"--n-title-font-weight":c,"--n-title-font-size":o,"--n-title-text-color":l,"--n-day-text-color":u,"--n-font-size":d,"--n-line-height":f,"--n-date-color-current":p,"--n-date-text-color-current":m,"--n-cell-color":g,"--n-cell-color-modal":_,"--n-cell-color-popover":y,"--n-cell-color-hover":h,"--n-cell-color-hover-modal":b,"--n-cell-color-hover-popover":x,"--n-bar-color":v}}),b=r?l(`calendar`,void 0,y,e):void 0;return{mergedClsPrefix:t,locale:a,dateLocale:o,now:s,mergedValue:f,monthTs:c,dateItems:E(()=>Z(c.value,f.value,s,a.value.firstDayOfWeek,!0)),doUpdateValue:m,handleTodayClick:_,handlePrevClick:h,handleNextClick:g,mergedTheme:i,cssVars:r?void 0:y,themeClass:b?.themeClass,onRender:b?.onRender}},render(){let{isDateDisabled:e,mergedClsPrefix:t,monthTs:n,cssVars:r,mergedValue:i,mergedTheme:a,$slots:c,locale:{monthBeforeYear:l,today:u},dateLocale:{locale:d},handleTodayClick:p,handlePrevClick:h,handleNextClick:g,onRender:_}=this;_?.();let v=i&&q(i).valueOf(),b=J(n),x=K(n)+1;return y(),k(`div`,{class:o([`${t}-calendar`,this.themeClass]),style:S(r)},[O(`div`,{class:o(`${t}-calendar-header`)},[O(`div`,{class:o(`${t}-calendar-header__title`)},[f(()=>s(c.header,{year:b,month:x},()=>{let e=X(n,`MMMM`,{locale:d});return[l?`${e} ${b}`:`${b} ${e}`]}))],2),O(`div`,{class:o(`${t}-calendar-header__extra`)},[T(U,null,{default:()=>(y(),k(A,null,[(y(),M(z,{size:`small`,onClick:h,theme:a.peers.Button,themeOverrides:a.peerOverrides.Button},{icon:()=>(y(),M(m,{clsPrefix:t,class:o(`${t}-calendar-prev-btn`)},{default:()=>(y(),M(W))},1032,[`clsPrefix`,`class`]))},1032,[`onClick`,`theme`,`themeOverrides`])),(y(),M(z,{size:`small`,onClick:p,theme:a.peers.Button,themeOverrides:a.peerOverrides.Button},{default:()=>u},1032,[`onClick`,`theme`,`themeOverrides`])),(y(),M(z,{size:`small`,onClick:g,theme:a.peers.Button,themeOverrides:a.peerOverrides.Button},{icon:()=>(y(),M(m,{clsPrefix:t,class:o(`${t}-calendar-next-btn`)},{default:()=>(y(),M(G))},1032,[`clsPrefix`,`class`]))},1032,[`onClick`,`theme`,`themeOverrides`]))],64))},1024)],2)],2),O(`div`,{class:o(`${t}-calendar-dates`)},[f(()=>this.dateItems.map(({dateObject:n,ts:r,inCurrentMonth:i,isCurrentDate:a},s)=>{let{year:l,month:u,date:p}=n,m=X(r,`yyyy-MM-dd`),h=!i,g=e?.(r)===!0,_=v===q(r).valueOf();return y(),k(`div`,{key:`${x}-${s}`,class:o([`${t}-calendar-cell`,g&&`${t}-calendar-cell--disabled`,h&&`${t}-calendar-cell--other-month`,g&&`${t}-calendar-cell--not-allowed`,a&&`${t}-calendar-cell--current`,_&&`${t}-calendar-cell--selected`]),onClick:()=>{if(g)return;let e=Q(r).valueOf();this.monthTs=e,h&&this.onPanelChange?.({year:J(e),month:K(e)+1}),this.doUpdateValue(r,{year:l,month:u+1,date:p})}},[O(`div`,{class:o(`${t}-calendar-date`)},[O(`div`,{class:o(`${t}-calendar-date__date`),title:m},[f(()=>p)],10,ce),f(()=>s<7&&(y(),k(`div`,{class:o(`${t}-calendar-date__day`),title:m},[f(()=>X(r,`EEE`,{locale:d}))],10,oe)))],2),f(()=>c.default?.({year:l,month:u+1,date:p})),O(`div`,{class:o(`${t}-calendar-cell__bar`)},null,2)],10,se)}))],2)],6)}}),$=e(re(),1),de={class:`page-content mb-5`},fe={class:`calendar-week-header`,"aria-hidden":`true`},pe=[`onClick`],me={class:`flex flex-col gap-1 w-full min-h-0 flex-1 overflow-y-auto`},he=[`onClick`],ge={class:`dialog-footer`},_e=ie(_({name:`TemplateCalendar`,__name:`index`,setup(e){let t=[{label:`基本`,value:`primary`},{label:`成功`,value:`success`},{label:`警告`,value:`warning`},{label:`危险`,value:`danger`}],n=[`一`,`二`,`三`,`四`,`五`,`六`,`日`],r=C((0,$.default)(`2025-02-07`)),i=C(!1),a=C(`添加事件`),o=C(-1),s=E({get:()=>r.value.valueOf(),set:e=>{r.value=(0,$.default)(e)}}),c=(e,t,n)=>`${e}-${String(t).padStart(2,`0`)}-${String(n).padStart(2,`0`)}`,l=C([{date:`2025-02-01`,content:`产品需求评审`,type:`primary`},{date:`2025-02-03`,endDate:`2025-02-05`,content:`项目周报会议（跨日期）`,type:`primary`},{date:`2025-02-10`,content:`瑜伽课程`,type:`success`},{date:`2025-02-15`,content:`团队建设活动`,type:`primary`},{date:`2025-02-20`,content:`健身训练`,type:`success`},{date:`2025-02-20`,content:`代码评审`,type:`danger`},{date:`2025-02-20`,content:`团队午餐`,type:`primary`},{date:`2025-02-20`,content:`项目进度汇报`,type:`warning`},{date:`2025-02-28`,content:`月度总结会`,type:`warning`}]),u=C({date:``,endDate:``,content:``,type:`primary`}),d=E(()=>o.value>=0),f=e=>u.value.date?e<(0,$.default)(u.value.date).startOf(`day`).valueOf():!1,p=(e=`primary`)=>({primary:{bgClass:`bg-theme/12`,textClass:`text-theme`},success:{bgClass:`bg-success/12`,textClass:`text-success`},warning:{bgClass:`bg-warning/12`,textClass:`text-warning`},danger:{bgClass:`bg-danger/12`,textClass:`text-danger`}})[e],m=e=>l.value.filter(t=>{let n=new Date(t.date),r=new Date(e),i=t.endDate?new Date(t.endDate):new Date(t.date);return r>=n&&r<=i}).map(e=>{let{bgClass:t,textClass:n}=p(e.type);return{...e,bgClass:t,textClass:n}}),_=()=>{u.value={date:``,endDate:``,content:``,type:`primary`},o.value=-1},v=e=>{a.value=`添加事件`,u.value={date:e,content:``,type:`primary`},o.value=-1,i.value=!0},S=e=>{a.value=`编辑事件`,u.value={...e},o.value=l.value.findIndex(t=>t.date===e.date&&t.content===e.content),i.value=!0},F=()=>{u.value.content&&u.value.date&&(d.value?l.value[o.value]={...u.value}:l.value.push({...u.value}),i.value=!1,_())},I=()=>{d.value&&(l.value.splice(o.value,1),i.value=!1,_())};return(e,r)=>{let o=ue,l=H,p=V,C=te,E=ne,R=ee,U=B,W=z,G=L;return y(),k(`div`,de,[O(`div`,fe,[(y(),k(A,null,x(n,e=>O(`span`,{key:e},g(e),1)),64))]),T(o,{value:h(s),"onUpdate:value":r[0]||(r[0]=e=>D(s)?s.value=e:null),"first-day-of-week":1},{default:w(({year:e,month:t,date:n})=>[O(`div`,{class:`calendar-cell-overlay`,onClick:r=>v(c(e,t,n))},[O(`div`,me,[(y(!0),k(A,null,x(m(c(e,t,n)),e=>(y(),k(`div`,{key:`${e.date}-${e.content}`,onClick:P(t=>S(e),[`stop`])},[O(`div`,{class:b([`min-w-25 px-3 py-1.5 overflow-hidden text-xs/6 font-medium text-ellipsis whitespace-nowrap rounded hover:opacity-80`,[e.bgClass,e.textClass]])},g(e.content),3)],8,he))),128))])],8,pe)]),_:1},8,[`value`]),T(G,{show:h(i),"onUpdate:show":r[5]||(r[5]=e=>D(i)?i.value=e:null),preset:`card`,title:h(a),style:{width:`600px`},onAfterLeave:_},{footer:w(()=>[O(`span`,ge,[h(d)?(y(),M(W,{key:0,type:`error`,onClick:I},{default:w(()=>[...r[6]||(r[6]=[N(` 删除 `,-1)])]),_:1})):j(``,!0),T(W,{type:`primary`,onClick:F},{default:w(()=>[N(g(h(d)?`更新`:`添加`),1)]),_:1})])]),default:w(()=>[T(U,{model:h(u),"label-width":`80px`},{default:w(()=>[T(p,{label:`活动标题`,required:``},{default:w(()=>[T(l,{value:h(u).content,"onUpdate:value":r[1]||(r[1]=e=>h(u).content=e),placeholder:`请输入活动标题`},null,8,[`value`])]),_:1}),T(p,{label:`事件颜色`},{default:w(()=>[T(E,{value:h(u).type,"onUpdate:value":r[2]||(r[2]=e=>h(u).type=e)},{default:w(()=>[(y(),k(A,null,x(t,e=>T(C,{key:e.value,value:e.value},{default:w(()=>[N(g(e.label),1)]),_:2},1032,[`value`])),64))]),_:1},8,[`value`])]),_:1}),T(p,{label:`开始日期`,required:``},{default:w(()=>[T(R,{style:{width:`100%`},"formatted-value":h(u).date,"onUpdate:formattedValue":r[3]||(r[3]=e=>h(u).date=e),placeholder:`选择日期`,"value-format":`yyyy-MM-dd`},null,8,[`formatted-value`])]),_:1}),T(p,{label:`结束日期`},{default:w(()=>[T(R,{style:{width:`100%`},"formatted-value":h(u).endDate,"onUpdate:formattedValue":r[4]||(r[4]=e=>h(u).endDate=e),placeholder:`选择结束日期`,"value-format":`yyyy-MM-dd`,"is-date-disabled":f},null,8,[`formatted-value`])]),_:1})]),_:1},8,[`model`])]),_:1},8,[`show`,`title`])])}}}),[[`__scopeId`,`data-v-f2476bf6`]]);export{_e as default};