import{at as e,ct as t,g as n,it as r,lt as i,st as a,w as o,y as s}from"./resolve-slot-D0ESJhJD.js";import{t as c}from"./use-rtl-B41EZXdW.js";import{H as l,S as u,V as d,h as f}from"./runtime-core.esm-bundler-B5qSvmKr.js";import{t as p}from"./use-style-CXm9Jcwk.js";import{r as m}from"./Button-DUNxlS0h.js";var h=`0!important`,g=`-1px!important`;function _(n){return t(`${n}-type`,[r(`& +`,[e(`button`,{},[t(`${n}-type`,[a(`border`,{borderLeftWidth:h}),a(`state-border`,{left:g})])])])])}function v(n){return t(`${n}-type`,[r(`& +`,[e(`button`,[t(`${n}-type`,[a(`border`,{borderTopWidth:h}),a(`state-border`,{top:g})])])])])}var y=e(`button-group`,`
 flex-wrap: nowrap;
 display: inline-flex;
 position: relative;
`,[i(`vertical`,{flexDirection:`row`},[i(`rtl`,[e(`button`,[r(`&:first-child:not(:last-child)`,`
 margin-right: ${h};
 border-top-right-radius: ${h};
 border-bottom-right-radius: ${h};
 `),r(`&:last-child:not(:first-child)`,`
 margin-left: ${h};
 border-top-left-radius: ${h};
 border-bottom-left-radius: ${h};
 `),r(`&:not(:first-child):not(:last-child)`,`
 margin-left: ${h};
 margin-right: ${h};
 border-radius: ${h};
 `),_(`default`),t(`ghost`,[_(`primary`),_(`info`),_(`success`),_(`warning`),_(`error`)])])])]),t(`vertical`,{flexDirection:`column`},[e(`button`,[r(`&:first-child:not(:last-child)`,`
 margin-bottom: ${h};
 margin-left: ${h};
 margin-right: ${h};
 border-bottom-left-radius: ${h};
 border-bottom-right-radius: ${h};
 `),r(`&:last-child:not(:first-child)`,`
 margin-top: ${h};
 margin-left: ${h};
 margin-right: ${h};
 border-top-left-radius: ${h};
 border-top-right-radius: ${h};
 `),r(`&:not(:first-child):not(:last-child)`,`
 margin: ${h};
 border-radius: ${h};
 `),v(`default`),t(`ghost`,[v(`primary`),v(`info`),v(`success`),v(`warning`),v(`error`)])])])]),b=u({name:`ButtonGroup`,props:{size:String,vertical:Boolean},setup(e){let{mergedClsPrefixRef:t,mergedRtlRef:n}=o(e);return p(`-button-group`,y,t),l(m,e),{rtlEnabled:c(`ButtonGroup`,n,t),mergedClsPrefix:t}},render(){let{mergedClsPrefix:e}=this;return d(),f(`div`,{class:n([`${e}-button-group`,this.rtlEnabled&&`${e}-button-group--rtl`,this.vertical&&`${e}-button-group--vertical`]),role:`group`},[s(()=>this.$slots.default?.())],2)}});export{b as t};