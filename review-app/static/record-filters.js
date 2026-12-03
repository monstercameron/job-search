// The full collection is already on the page. Keep these view settings local
// to this history entry; sorting a profile or document list never edits it.
const nameSorts = [["name", "Name, A to Z"], ["-name", "Name, Z to A"]];
const dateSorts = [["-date", "Newest first"], ["date", "Oldest first"]];
const modes = {
  answers: {label:"questions", facet:"Answer status", scope:"Reuse scope", sorts:[["-count","Most linked jobs"], ...nameSorts]},
  questions: {label:"questions", facet:"Answer status", scope:"Reuse scope", sorts:nameSorts},
  outcomes: {label:"groups", facet:"Group by", sorts:[["-sent","Most applications"],["-replyRate","Highest reply rate"],["-interviewRate","Highest interview rate"], ...nameSorts]},
  mail: {label:"messages", facet:"Recorded message type", sorts:[...dateSorts,["company","Employer, A to Z"],["due","Earliest follow-up"]]},
  checks: {label:"checks", facet:"Posting status", sorts:dateSorts},
  history: {label:"submissions", facet:"Attachments", sorts:[...dateSorts, ...nameSorts]},
  activity: {label:"events", facet:"Event type", sorts:[...dateSorts, ...nameSorts]},
  docs: {label:"documents", facet:"Document type", sorts:[...dateSorts, ...nameSorts]},
  profile: {label:"entries", facet:"Résumé inclusion", scope:"Section", sorts:[...nameSorts,["-date","Latest start date"],["date","Earliest start date"]]},
  versions: {label:"versions", facet:"Employer", sorts:[...dateSorts, ...nameSorts,["company","Employer, A to Z"]]},
  variants: {label:"applications", facet:"Application stage", sorts:[["company","Employer, A to Z"],...nameSorts]},
  chart: {label:"rows", sorts:[]}
};
const collator = new Intl.Collator(undefined,{numeric:true,sensitivity:"base"});

function control(label, element) {
  const wrapper = document.createElement("label");
  wrapper.append(label,element);
  return wrapper;
}
function menu(choices) {
  const select = document.createElement("select");
  for (const [value,label] of choices) select.add(new Option(label,value));
  return select;
}
function orderValue(row,key) {
  if (key.startsWith("col-")) {
    const value=row.cells[Number(key.slice(4))]?.textContent.trim() || "";
    if (/^-?[\d,]+(\.\d+)?%?$/.test(value)) return Number(value.replace(/[,%]/g,""));
    return value;
  }
  if (key==="replyRate" || key==="interviewRate") {
    const count = key==="replyRate" ? row.dataset.replies : row.dataset.interviews;
    return Number(row.dataset.sent) ? Number(count)/Number(row.dataset.sent) : "";
  }
  return row.dataset[key] ?? "";
}
class RecordFilters extends HTMLElement {
  connectedCallback() {
    queueMicrotask(()=>{if(this.isConnected && !this.childElementCount) this.build();});
  }
  build() {
    const config=modes[this.getAttribute("mode")];
    const id=this.getAttribute("for");
    const lists=[...document.querySelectorAll("[data-record-list]")].filter(list=>list.dataset.recordList===id);
    const groups=lists.map(list=>({list, rows:[...list.children].filter(row=>row.hasAttribute("data-record"))}));
    const rows=groups.flatMap(group=>group.rows);
    if (!config || !rows.length) return;
    const key=location.pathname+"?"+new URLSearchParams(location.search).get("job")+"|"+id;
    const saved=history.state?.recordFilters?.[key] || {};
    const search=document.createElement("input");
    search.type="search"; search.value=saved.q || ""; search.autocomplete="off";
    const bar=document.createElement("div");
    bar.className="record-bar";
    bar.append(control("Search "+config.label,search));
    const facets=[];
    for(const prop of ["facet","scope"]){
      if(!config[prop]) continue;
      const values=[...new Set(rows.map(row=>row.dataset[prop]).filter(Boolean))].sort(collator.compare);
      if(!values.length) continue;
      const select=menu([["","All"],...values.map(v=>[v,v])]);
      if(values.includes(saved[prop])) select.value=saved[prop];
      bar.append(control(config[prop],select));
      facets.push([prop,select]);
    }
    let sortOptions=config.sorts;
    if(config===modes.chart){
      const heads=lists[0].closest("table").tHead.rows[0].cells;
      sortOptions=[...heads].flatMap((cell,i)=>[["col-"+i,cell.textContent+" ↑"],["-col-"+i,cell.textContent+" ↓"]]);
    }
    const sort=menu([["","Original order"],...sortOptions]);
    if(sortOptions.some(([v])=>v===saved.sort)) sort.value=saved.sort;
    bar.append(control("Sort "+config.label,sort));
    const reset=document.createElement("button"); reset.type="button";reset.className="btn quiet";reset.textContent="Reset";
    const status=document.createElement("span");status.className="meta";status.setAttribute("role","status");
    bar.append(reset,status); this.append(bar);
    const text=new Map(rows.map(row=>[row,(row.dataset.find ?? row.textContent).toLocaleLowerCase()]));
    const apply=(remember)=>{
      const terms=search.value.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean);
      const desc=sort.value.startsWith("-"), field=desc?sort.value.slice(1):sort.value;
      let shown=0;
      for(const {list,rows:original} of groups){
        const ordered=[...original];
        if(field) ordered.sort((a,b)=>{
          const x=orderValue(a,field),y=orderValue(b,field);
          if(x==="" || y==="") return Number(x==="")-Number(y==="");
          const cmp=typeof x==="number" && typeof y==="number" ? x-y : collator.compare(x,y);
          return desc ? -cmp : cmp;
        });
        for(const [i,row] of ordered.entries()){
          row.hidden=!terms.every(t=>text.get(row).includes(t)) || facets.some(([prop,select])=>select.value && select.value!==row.dataset[prop]);
          if(!row.hidden) shown++;
          if(list.children[i]!==row) list.insertBefore(row,list.children[i] || null);
        }
      }
      status.textContent=shown+" of "+rows.length+" "+(rows.length===1 ? (config.label==="entries"?"entry":config.label.slice(0,-1)) : config.label);
      reset.disabled=!search.value && !sort.value && facets.every(([,s])=>!s.value);
      if(remember){
        const selection={q:search.value,sort:sort.value};
        for(const [prop,el] of facets) selection[prop]=el.value;
        history.replaceState({...history.state,recordFilters:{...history.state?.recordFilters,[key]:selection}},"");
      }
    };
    search.addEventListener("input",()=>apply(true));
    bar.addEventListener("change",()=>apply(true));
    reset.addEventListener("click",()=>{search.value="";sort.value="";for(const [,s] of facets)s.value="";apply(true);search.focus();});
    apply(false);
  }
}
customElements.define("record-filters",RecordFilters);
