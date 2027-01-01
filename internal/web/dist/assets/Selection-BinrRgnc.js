import{at as e,c as t,ct as n,g as r,it as i,l as a,lt as o,st as s,ut as c,w as l,y as u}from"./resolve-slot-D0ESJhJD.js";import{t as d}from"./use-rtl-B41EZXdW.js";import{p as f}from"./light-D4diJaDS.js";import{a as p}from"./replaceable-CG1Qs4lR.js";import{t as m}from"./Popover-DfEILjfp.js";import{i as h,o as g}from"./Scrollbar-D9NqNphl.js";import{F as _,M as v,R as y,S as b,St as x,V as S,Wt as C,_t as w,d as T,f as E,h as D,i as O,it as k,j as A,p as j,rt as M}from"./runtime-core.esm-bundler-B5qSvmKr.js";import{d as N}from"./vue-i18n-D4LRfH1J.js";import{t as P}from"./src-091rUp-g.js";import{t as F}from"./Tag-CfwO544n.js";import{t as I}from"./Suffix-RH0NE_XF.js";function L(e){switch(typeof e){case`string`:return e||void 0;case`number`:return String(e);default:return}}function R(e,t){t&&(y(()=>{let{value:n}=e;n&&h.registerHandler(n,t)}),M(e,(e,t)=>{t&&h.unregisterHandler(t)},{deep:!1}),_(()=>{let{value:t}=e;t&&h.unregisterHandler(t)}))}var z=i([e(`base-selection`,`
 --n-padding-single: var(--n-padding-single-top) var(--n-padding-single-right) var(--n-padding-single-bottom) var(--n-padding-single-left);
 --n-padding-multiple: var(--n-padding-multiple-top) var(--n-padding-multiple-right) var(--n-padding-multiple-bottom) var(--n-padding-multiple-left);
 position: relative;
 z-index: auto;
 box-shadow: none;
 width: 100%;
 max-width: 100%;
 display: inline-block;
 vertical-align: bottom;
 border-radius: var(--n-border-radius);
 min-height: var(--n-height);
 line-height: 1.5;
 font-size: var(--n-font-size);
 `,[e(`base-loading`,`
 color: var(--n-loading-color);
 `),e(`base-selection-tags`,`min-height: var(--n-height);`),s(`border, state-border`,`
 position: absolute;
 left: 0;
 right: 0;
 top: 0;
 bottom: 0;
 pointer-events: none;
 border: var(--n-border);
 border-radius: inherit;
 transition:
 box-shadow .3s var(--n-bezier),
 border-color .3s var(--n-bezier);
 `),s(`state-border`,`
 z-index: 1;
 border-color: #0000;
 `),e(`base-suffix`,`
 cursor: pointer;
 position: absolute;
 top: 50%;
 transform: translateY(-50%);
 right: 10px;
 `,[s(`arrow`,`
 font-size: var(--n-arrow-size);
 color: var(--n-arrow-color);
 transition: color .3s var(--n-bezier);
 `)]),e(`base-selection-overlay`,`
 display: flex;
 align-items: center;
 white-space: nowrap;
 pointer-events: none;
 position: absolute;
 top: 0;
 right: 0;
 bottom: 0;
 left: 0;
 padding: var(--n-padding-single);
 transition: color .3s var(--n-bezier);
 `,[s(`wrapper`,`
 flex-basis: 0;
 flex-grow: 1;
 overflow: hidden;
 text-overflow: ellipsis;
 `)]),e(`base-selection-placeholder`,`
 color: var(--n-placeholder-color);
 `,[s(`inner`,`
 max-width: 100%;
 overflow: hidden;
 `)]),e(`base-selection-tags`,`
 cursor: pointer;
 outline: none;
 box-sizing: border-box;
 position: relative;
 z-index: auto;
 display: flex;
 padding: var(--n-padding-multiple);
 flex-wrap: wrap;
 align-items: center;
 width: 100%;
 vertical-align: bottom;
 background-color: var(--n-color);
 border-radius: inherit;
 transition:
 color .3s var(--n-bezier),
 box-shadow .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 `),e(`base-selection-label`,`
 height: var(--n-height);
 display: inline-flex;
 width: 100%;
 vertical-align: bottom;
 cursor: pointer;
 outline: none;
 z-index: auto;
 box-sizing: border-box;
 position: relative;
 transition:
 color .3s var(--n-bezier),
 box-shadow .3s var(--n-bezier),
 background-color .3s var(--n-bezier);
 border-radius: inherit;
 background-color: var(--n-color);
 align-items: center;
 `,[e(`base-selection-input`,`
 font-size: inherit;
 line-height: inherit;
 outline: none;
 cursor: pointer;
 box-sizing: border-box;
 border:none;
 width: 100%;
 padding: var(--n-padding-single);
 background-color: #0000;
 color: var(--n-text-color);
 transition: color .3s var(--n-bezier);
 caret-color: var(--n-caret-color);
 `,[s(`content`,`
 text-overflow: ellipsis;
 overflow: hidden;
 white-space: nowrap; 
 `)]),s(`render-label`,`
 color: var(--n-text-color);
 `)]),o(`disabled`,[i(`&:hover`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-hover);
 border: var(--n-border-hover);
 `)]),n(`focus`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-focus);
 border: var(--n-border-focus);
 `)]),n(`active`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-active);
 border: var(--n-border-active);
 `),e(`base-selection-label`,`background-color: var(--n-color-active);`),e(`base-selection-tags`,`background-color: var(--n-color-active);`)])]),n(`disabled`,`cursor: not-allowed;`,[s(`arrow`,`
 color: var(--n-arrow-color-disabled);
 `),e(`base-selection-label`,`
 cursor: not-allowed;
 background-color: var(--n-color-disabled);
 `,[e(`base-selection-input`,`
 cursor: not-allowed;
 color: var(--n-text-color-disabled);
 `),s(`render-label`,`
 color: var(--n-text-color-disabled);
 `)]),e(`base-selection-tags`,`
 cursor: not-allowed;
 background-color: var(--n-color-disabled);
 `),e(`base-selection-placeholder`,`
 cursor: not-allowed;
 color: var(--n-placeholder-color-disabled);
 `)]),e(`base-selection-input-tag`,`
 height: calc(var(--n-height) - 6px);
 line-height: calc(var(--n-height) - 6px);
 outline: none;
 display: none;
 position: relative;
 margin-bottom: 3px;
 max-width: 100%;
 vertical-align: bottom;
 `,[s(`input`,`
 font-size: inherit;
 font-family: inherit;
 min-width: 1px;
 padding: 0;
 background-color: #0000;
 outline: none;
 border: none;
 max-width: 100%;
 overflow: hidden;
 width: 1em;
 line-height: inherit;
 cursor: pointer;
 color: var(--n-text-color);
 caret-color: var(--n-caret-color);
 `),s(`mirror`,`
 position: absolute;
 left: 0;
 top: 0;
 white-space: pre;
 visibility: hidden;
 user-select: none;
 -webkit-user-select: none;
 opacity: 0;
 `)]),[`warning`,`error`].map(t=>n(`${t}-status`,[s(`state-border`,`border: var(--n-border-${t});`),o(`disabled`,[i(`&:hover`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-hover-${t});
 border: var(--n-border-hover-${t});
 `)]),n(`active`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-active-${t});
 border: var(--n-border-active-${t});
 `),e(`base-selection-label`,`background-color: var(--n-color-active-${t});`),e(`base-selection-tags`,`background-color: var(--n-color-active-${t});`)]),n(`focus`,[s(`state-border`,`
 box-shadow: var(--n-box-shadow-focus-${t});
 border: var(--n-border-focus-${t});
 `)])])]))]),e(`base-selection-popover`,`
 margin-bottom: -3px;
 display: flex;
 flex-wrap: wrap;
 margin-right: -8px;
 `),e(`base-selection-tag-wrapper`,`
 max-width: 100%;
 display: inline-flex;
 padding: 0 7px 3px 0;
 `,[i(`&:last-child`,`padding-right: 0;`),e(`tag`,`
 font-size: 14px;
 max-width: 100%;
 `,[s(`content`,`
 line-height: 1.25;
 text-overflow: ellipsis;
 overflow: hidden;
 `)])])]),B=[`disabled`,`value`,`autofocus`,`onBlur`,`onFocus`,`onKeydown`,`onInput`,`onCompositionstart`,`onCompositionend`],V=[`tabindex`],H=[`title`],U=[`value`,`readonly`,`disabled`,`autofocus`,`onFocus`,`onBlur`,`onInput`,`onCompositionstart`,`onCompositionend`],W=[`tabindex`],G=[`onClick`,`onMouseenter`,`onMouseleave`,`onKeydown`,`onFocusin`,`onFocusout`,`onMousedown`],K=b({name:`InternalSelection`,props:{...t.props,clsPrefix:{type:String,required:!0},bordered:{type:Boolean,default:void 0},active:Boolean,pattern:{type:String,default:``},placeholder:String,selectedOption:{type:Object,default:null},selectedOptions:{type:Array,default:null},labelField:{type:String,default:`label`},valueField:{type:String,default:`value`},multiple:Boolean,filterable:Boolean,clearable:Boolean,disabled:Boolean,size:{type:String,default:`medium`},loading:Boolean,autofocus:Boolean,showArrow:{type:Boolean,default:!0},inputProps:Object,focused:Boolean,renderTag:Function,onKeydown:Function,onClick:Function,onBlur:Function,onFocus:Function,onDeleteOption:Function,maxTagCount:[String,Number],ellipsisTagPopoverProps:Object,onClear:Function,onPatternInput:Function,onPatternFocus:Function,onPatternBlur:Function,renderLabel:Function,status:String,inlineThemeDisabled:Boolean,ignoreComposition:{type:Boolean,default:!0},onResize:Function},setup(e){let{mergedClsPrefixRef:n,mergedRtlRef:r}=l(e),i=d(`InternalSelection`,r,n),o=w(null),s=w(null),u=w(null),m=w(null),h=w(null),g=w(null),_=w(null),b=w(null),S=w(null),C=w(null),E=w(!1),D=w(!1),O=w(!1),A=t(`InternalSelection`,`-internal-selection`,z,N,e,x(e,`clsPrefix`)),j=T(()=>e.clearable&&!e.disabled&&(O.value||e.active)),P=T(()=>e.selectedOption?e.renderTag?e.renderTag({option:e.selectedOption,handleClose:()=>{}}):e.renderLabel?e.renderLabel(e.selectedOption,!0):f(e.selectedOption[e.labelField],e.selectedOption,!0):e.placeholder),F=T(()=>{let t=e.selectedOption;if(t)return t[e.labelField]}),I=T(()=>e.multiple?!!(Array.isArray(e.selectedOptions)&&e.selectedOptions.length):e.selectedOption!==null);function L(){let{value:t}=o;if(t){let{value:n}=s;n&&(n.style.width=`${t.offsetWidth}px`,e.maxTagCount!==`responsive`&&S.value?.sync({showAllItemsBeforeCalculate:!1}))}}function B(){let{value:e}=C;e&&(e.style.display=`none`)}function V(){let{value:e}=C;e&&(e.style.display=`inline-block`)}M(x(e,`active`),e=>{e||B()}),M(x(e,`pattern`),()=>{e.multiple&&v(L)});function H(t){let{onFocus:n}=e;n&&n(t)}function U(t){let{onBlur:n}=e;n&&n(t)}function W(t){let{onDeleteOption:n}=e;n&&n(t)}function G(t){let{onClear:n}=e;n&&n(t)}function K(t){let{onPatternInput:n}=e;n&&n(t)}function ee(e){e.relatedTarget&&u.value?.contains(e.relatedTarget)||H(e)}function te(e){u.value?.contains(e.relatedTarget)||U(e)}function ne(e){G(e)}function re(){O.value=!0}function q(){O.value=!1}function J(t){e.active&&e.filterable&&t.target!==s.value&&t.preventDefault()}function Y(e){W(e)}let X=w(!1);function ie(t){if(t.key===`Backspace`&&!X.value&&!e.pattern.length){let{selectedOptions:t}=e;t?.length&&Y(t[t.length-1])}}let Z=null;function ae(t){let{value:n}=o;n&&(n.textContent=t.target.value,L()),e.ignoreComposition&&X.value?Z=t:K(t)}function oe(){X.value=!0}function se(){X.value=!1,e.ignoreComposition&&K(Z),Z=null}function ce(t){D.value=!0,e.onPatternFocus?.(t)}function le(t){D.value=!1,e.onPatternBlur?.(t)}function ue(){if(e.filterable)D.value=!1,g.value?.blur(),s.value?.blur();else if(e.multiple){let{value:e}=m;e?.blur()}else{let{value:e}=h;e?.blur()}}function de(){e.filterable?(D.value=!1,g.value?.focus()):e.multiple?m.value?.focus():h.value?.focus()}function fe(){let{value:e}=s;e&&(V(),e.focus())}function pe(){let{value:e}=s;e&&e.blur()}function me(e){let{value:t}=_;t&&t.setTextContent(`+${e}`)}function he(){let{value:e}=b;return e}function ge(){return s.value}let Q=null;function $(){Q!==null&&window.clearTimeout(Q)}function _e(){e.active||($(),Q=window.setTimeout(()=>{I.value&&(E.value=!0)},100))}function ve(){$()}function ye(e){e||($(),E.value=!1)}M(I,e=>{e||(E.value=!1)}),y(()=>{k(()=>{let t=g.value;t&&(e.disabled?t.removeAttribute(`tabindex`):t.tabIndex=D.value?-1:0)})}),R(u,e.onResize);let{inlineThemeDisabled:be}=e,xe=T(()=>{let{size:t}=e,{common:{cubicBezierEaseInOut:n},self:{fontWeight:r,borderRadius:i,color:a,placeholderColor:o,textColor:s,paddingSingle:l,paddingMultiple:u,caretColor:d,colorDisabled:f,textColorDisabled:m,placeholderColorDisabled:h,colorActive:g,boxShadowFocus:_,boxShadowActive:v,boxShadowHover:y,border:b,borderFocus:x,borderHover:S,borderActive:C,arrowColor:w,arrowColorDisabled:T,loadingColor:E,colorActiveWarning:D,boxShadowFocusWarning:O,boxShadowActiveWarning:k,boxShadowHoverWarning:j,borderWarning:M,borderFocusWarning:N,borderHoverWarning:P,borderActiveWarning:F,colorActiveError:I,boxShadowFocusError:L,boxShadowActiveError:R,boxShadowHoverError:z,borderError:B,borderFocusError:V,borderHoverError:H,borderActiveError:U,clearColor:W,clearColorHover:G,clearColorPressed:K,clearSize:ee,arrowSize:te,[c(`height`,t)]:ne,[c(`fontSize`,t)]:re}}=A.value,q=p(l),J=p(u);return{"--n-bezier":n,"--n-border":b,"--n-border-active":C,"--n-border-focus":x,"--n-border-hover":S,"--n-border-radius":i,"--n-box-shadow-active":v,"--n-box-shadow-focus":_,"--n-box-shadow-hover":y,"--n-caret-color":d,"--n-color":a,"--n-color-active":g,"--n-color-disabled":f,"--n-font-size":re,"--n-height":ne,"--n-padding-single-top":q.top,"--n-padding-multiple-top":J.top,"--n-padding-single-right":q.right,"--n-padding-multiple-right":J.right,"--n-padding-single-left":q.left,"--n-padding-multiple-left":J.left,"--n-padding-single-bottom":q.bottom,"--n-padding-multiple-bottom":J.bottom,"--n-placeholder-color":o,"--n-placeholder-color-disabled":h,"--n-text-color":s,"--n-text-color-disabled":m,"--n-arrow-color":w,"--n-arrow-color-disabled":T,"--n-loading-color":E,"--n-color-active-warning":D,"--n-box-shadow-focus-warning":O,"--n-box-shadow-active-warning":k,"--n-box-shadow-hover-warning":j,"--n-border-warning":M,"--n-border-focus-warning":N,"--n-border-hover-warning":P,"--n-border-active-warning":F,"--n-color-active-error":I,"--n-box-shadow-focus-error":L,"--n-box-shadow-active-error":R,"--n-box-shadow-hover-error":z,"--n-border-error":B,"--n-border-focus-error":V,"--n-border-hover-error":H,"--n-border-active-error":U,"--n-clear-size":ee,"--n-clear-color":W,"--n-clear-color-hover":G,"--n-clear-color-pressed":K,"--n-arrow-size":te,"--n-font-weight":r}}),Se=be?a(`internal-selection`,T(()=>e.size[0]),xe,e):void 0;return{mergedTheme:A,mergedClearable:j,mergedClsPrefix:n,rtlEnabled:i,patternInputFocused:D,filterablePlaceholder:P,label:F,selected:I,showTagsPanel:E,isComposing:X,counterRef:_,counterWrapperRef:b,patternInputMirrorRef:o,patternInputRef:s,selfRef:u,multipleElRef:m,singleElRef:h,patternInputWrapperRef:g,overflowRef:S,inputTagElRef:C,handleMouseDown:J,handleFocusin:ee,handleClear:ne,handleMouseEnter:re,handleMouseLeave:q,handleDeleteOption:Y,handlePatternKeyDown:ie,handlePatternInputInput:ae,handlePatternInputBlur:le,handlePatternInputFocus:ce,handleMouseEnterCounter:_e,handleMouseLeaveCounter:ve,handleFocusout:te,handleCompositionEnd:se,handleCompositionStart:oe,onPopoverUpdateShow:ye,focus:de,focusInput:fe,blur:ue,blurInput:pe,updateCounter:me,getCounter:he,getTail:ge,renderLabel:e.renderLabel,cssVars:be?void 0:xe,themeClass:Se?.themeClass,onRender:Se?.onRender}},render(){let{status:e,multiple:t,size:n,disabled:i,filterable:a,maxTagCount:o,bordered:s,clsPrefix:c,ellipsisTagPopoverProps:l,onRender:d,renderTag:p,renderLabel:h}=this;d?.();let _=o===`responsive`,v=typeof o==`number`,y=_||v,b=(S(),j(g,null,{default:()=>(S(),j(I,{clsPrefix:c,loading:this.loading,showArrow:this.showArrow,showClear:this.mergedClearable&&this.selected,onClear:this.handleClear},{default:()=>this.$slots.arrow?.()},1032,[`clsPrefix`,`loading`,`showArrow`,`showClear`,`onClear`]))},1024)),x;if(t){let{labelField:e}=this,t=t=>(S(),D(`div`,{class:r(`${c}-base-selection-tag-wrapper`),key:t.value},[p?(S(),D(O,{key:0},[u(()=>p({option:t,handleClose:()=>{this.handleDeleteOption(t)}}))],64)):(S(),j(F,{key:1,size:n,closable:!t.disabled,disabled:i,onClose:()=>{this.handleDeleteOption(t)},internalCloseIsButtonTag:!1,internalCloseFocusable:!1},{default:()=>h?h(t,!0):f(t[e],t,!0)},1032,[`size`,`closable`,`disabled`,`onClose`]))],2)),s=()=>(v?this.selectedOptions.slice(0,o):this.selectedOptions).map(t),d=a?(S(),D(`div`,{class:r(`${c}-base-selection-input-tag`),ref:`inputTagElRef`,key:`__input-tag__`},[E(`input`,A(this.inputProps,{ref:`patternInputRef`,tabindex:-1,disabled:i,value:this.pattern,autofocus:this.autofocus,class:`${c}-base-selection-input-tag__input`,onBlur:this.handlePatternInputBlur,onFocus:this.handlePatternInputFocus,onKeydown:this.handlePatternKeyDown,onInput:this.handlePatternInputInput,onCompositionstart:this.handleCompositionStart,onCompositionend:this.handleCompositionEnd}),null,16,B),E(`span`,{ref:`patternInputMirrorRef`,class:r(`${c}-base-selection-input-tag__mirror`)},[u(()=>this.pattern)],2)],2)):null,g=_?()=>(S(),D(`div`,{class:r(`${c}-base-selection-tag-wrapper`),ref:`counterWrapperRef`},[(S(),j(F,{size:n,ref:`counterRef`,onMouseenter:this.handleMouseEnterCounter,onMouseleave:this.handleMouseLeaveCounter,disabled:i},null,8,[`size`,`onMouseenter`,`onMouseleave`,`disabled`]))],2)):void 0,C;if(v){let e=this.selectedOptions.length-o;e>0&&(C=(t=>(S(),D(`div`,{class:r(`${c}-base-selection-tag-wrapper`),key:`__counter__`},[(S(),j(F,{size:n,ref:`counterRef`,onMouseenter:this.handleMouseEnterCounter,disabled:i},{default:()=>`+${e}`},1032,[`size`,`onMouseenter`,`disabled`]))],2)))(C))}let w=_?a?(S(),j(P,{key:3,ref:`overflowRef`,updateCounter:this.updateCounter,getCounter:this.getCounter,getTail:this.getTail,style:{width:`100%`,display:`flex`,overflow:`hidden`}},{default:s,counter:g,tail:()=>d},1032,[`updateCounter`,`getCounter`,`getTail`])):(S(),j(P,{key:4,ref:`overflowRef`,updateCounter:this.updateCounter,getCounter:this.getCounter,style:{width:`100%`,display:`flex`,overflow:`hidden`}},{default:s,counter:g},1032,[`updateCounter`,`getCounter`])):v&&C?s().concat(C):s(),T=y?()=>(S(),D(`div`,{class:r(`${c}-base-selection-popover`)},[_?(S(),D(O,{key:0},[u(()=>s())],64)):(S(),D(O,{key:1},[u(()=>this.selectedOptions.map(t))],64))],2)):void 0,k=y?{show:this.showTagsPanel,trigger:`hover`,overlap:!0,placement:`top`,width:`trigger`,onUpdateShow:this.onPopoverUpdateShow,theme:this.mergedTheme.peers.Popover,themeOverrides:this.mergedTheme.peerOverrides.Popover,...l}:null,M=!this.selected&&(!this.active||!this.pattern&&!this.isComposing)?(S(),D(`div`,{key:5,class:r(`${c}-base-selection-placeholder ${c}-base-selection-overlay`)},[E(`div`,{class:r(`${c}-base-selection-placeholder__inner`)},[u(()=>this.placeholder)],2)],2)):null,N=a?(S(),D(`div`,{key:6,ref:`patternInputWrapperRef`,class:r(`${c}-base-selection-tags`)},[u(()=>w),_?u(()=>null):(S(),D(O,{key:1},[u(()=>d)],64)),u(()=>b)],2)):(S(),D(`div`,{key:7,ref:`multipleElRef`,class:r(`${c}-base-selection-tags`),tabindex:i?void 0:0},[u(()=>w),u(()=>b)],10,V));x=(e=>(S(),D(O,{key:8},[y?(S(),j(m,A({key:0},k,{scrollable:!0,style:`max-height: calc(var(--v-target-height) * 6.6);`}),{trigger:()=>N,default:T},1040)):(S(),D(O,{key:1},[u(()=>N)],64)),u(()=>M)],64)))(x)}else if(a){let e=this.pattern||this.isComposing,t=this.active?!e:!this.selected,n=!this.active&&this.selected;x=(e=>(S(),D(`div`,{key:9,ref:`patternInputWrapperRef`,class:r(`${c}-base-selection-label`),title:this.patternInputFocused?void 0:L(this.label)},[E(`input`,A(this.inputProps,{ref:`patternInputRef`,class:`${c}-base-selection-input`,value:this.active?this.pattern:``,placeholder:``,readonly:i,disabled:i,tabindex:-1,autofocus:this.autofocus,onFocus:this.handlePatternInputFocus,onBlur:this.handlePatternInputBlur,onInput:this.handlePatternInputInput,onCompositionstart:this.handleCompositionStart,onCompositionend:this.handleCompositionEnd}),null,16,U),n?(S(),D(`div`,{class:r(`${c}-base-selection-label__render-label ${c}-base-selection-overlay`),key:`input`},[E(`div`,{class:r(`${c}-base-selection-overlay__wrapper`)},[p?(S(),D(O,{key:0},[u(()=>p({option:this.selectedOption,handleClose:()=>{}}))],64)):(S(),D(O,{key:1},[h?(S(),D(O,{key:0},[u(()=>h(this.selectedOption,!0))],64)):(S(),D(O,{key:1},[u(()=>f(this.label,this.selectedOption,!0))],64))],64))],2)],2)):u(()=>null),t?(S(),D(`div`,{class:r(`${c}-base-selection-placeholder ${c}-base-selection-overlay`),key:`placeholder`},[E(`div`,{class:r(`${c}-base-selection-overlay__wrapper`)},[u(()=>this.filterablePlaceholder)],2)],2)):u(()=>null),u(()=>b)],10,H)))(x)}else x=(e=>(S(),D(`div`,{key:10,ref:`singleElRef`,class:r(`${c}-base-selection-label`),tabindex:this.disabled?void 0:0},[this.label===void 0?(S(),D(`div`,{class:r(`${c}-base-selection-placeholder ${c}-base-selection-overlay`),key:`placeholder`},[E(`div`,{class:r(`${c}-base-selection-placeholder__inner`)},[u(()=>this.placeholder)],2)],2)):(S(),D(`div`,{class:r(`${c}-base-selection-input`),title:L(this.label),key:`input`},[E(`div`,{class:r(`${c}-base-selection-input__content`)},[p?(S(),D(O,{key:0},[u(()=>p({option:this.selectedOption,handleClose:()=>{}}))],64)):(S(),D(O,{key:1},[h?(S(),D(O,{key:0},[u(()=>h(this.selectedOption,!0))],64)):(S(),D(O,{key:1},[u(()=>f(this.label,this.selectedOption,!0))],64))],64))],2)],10,[`title`])),u(()=>b)],10,W)))(x);return S(),D(`div`,{ref:`selfRef`,class:r([`${c}-base-selection`,this.rtlEnabled&&`${c}-base-selection--rtl`,this.themeClass,e&&`${c}-base-selection--${e}-status`,{[`${c}-base-selection--active`]:this.active,[`${c}-base-selection--selected`]:this.selected||this.active&&this.pattern,[`${c}-base-selection--disabled`]:this.disabled,[`${c}-base-selection--multiple`]:this.multiple,[`${c}-base-selection--focus`]:this.focused}]),style:C(this.cssVars),onClick:this.onClick,onMouseenter:this.handleMouseEnter,onMouseleave:this.handleMouseLeave,onKeydown:this.onKeydown,onFocusin:this.handleFocusin,onFocusout:this.handleFocusout,onMousedown:this.handleMouseDown},[u(()=>x),s?(S(),D(`div`,{key:0,class:r(`${c}-base-selection__border`)},null,2)):u(()=>null),s?(S(),D(`div`,{key:2,class:r(`${c}-base-selection__state-border`)},null,2)):u(()=>null)],46,G)}});export{R as n,L as r,K as t};