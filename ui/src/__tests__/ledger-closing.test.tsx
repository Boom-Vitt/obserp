import { act } from "react";
import { expect, it } from "vitest";
import LedgerClosing from "../components/finance/LedgerClosing";
import { fiscalDates, lockPhrase } from "../components/finance/ledger-report";
import { fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

async function open(override:object,status=200,locale="th",afterPost?:object){
  let period:string;
  return mountAiPage(<LedgerClosing org="org" manage/>,(url,init)=>{
    const post=init?.method==="POST";
    if(post&&!afterPost)return json({error:"close_changed"},409);
    if(!post)period=url.split("=")[1];
    const dates=fiscalDates(period,12);
    const data={
      org_id:"org",org_name:"Synthetic",scope:"gl",period,year_end_month:12,
      year_start:dates.start,period_end:dates.monthEnd,year_end:dates.end===dates.monthEnd,transfer_state:dates.end===dates.monthEnd?"none":"not_applicable",
      version:"b".repeat(64),cycle:1,approvals:0,required:1,reviewed:false,prepared_by_me:false,approved_by_me:false,
      status:"open",actions:[],blockers:[],rows:[],tasks:[],balanced:true,pending_documents:0,pending_items:[],
      profit_satang:"0",monthly_profit_satang:"0",retained_satang:"0",locked_through:"",...(post?afterPost:override),
    };
    return json({...data,pending_items:data.pending_items.map((item:object)=>({...item,day:dates.monthEnd}))},status);
  },()=>localStorage.setItem("obserp:locale",locale));
}
it("keeps old undated expense reversals out of automatic posting and submission",async()=>{
  const page=await open({blockers:["pending","legacy_claim"],pending_documents:1,actions:["post","submit"]});
  expect(page.container.textContent).toContain("ไม่ทราบวันที่กลับรายการ");
  expect(page.find("gl-post-0")).toBeFalsy();
  expect(page.find("gl-submit")).toBeFalsy();
});
it("allows returning a period with an undated claim for investigation only",async()=>{
  const page=await open({status:"in_review",blockers:["legacy_claim"],actions:["review","approve","return"]},200,"en");
  expect(page.container.textContent).toContain("missing reversal date");
  expect(page.find("gl-review")).toBeFalsy();
  expect(page.find("gl-approve")).toBeFalsy();
  expect(page.find("gl-return")).toBeTruthy();
});
it("explains cash settlement before final lock without generating a journal",async()=>{
  const page=await open({status:"closed",actions:["lock"]});
  expect(page.container.textContent).toContain("“จ่ายแล้ว”");
  expect(page.container.textContent).toContain("ไม่ตัดเงินสดหรือเงินฝากธนาคารอัตโนมัติ");
  expect(page.container.textContent).toContain("เฉพาะที่ยังไม่ได้ลง");
  expect(page.fetcher).toHaveBeenCalledTimes(1);
});
it("reminds the preparer to reconcile paid claims against payment evidence",async()=>{
  const page=await open({},200,"en");
  expect(page.container.textContent).toContain("does not automatically reduce cash or bank balances");
  expect(page.container.textContent).toContain("only if it is missing");
});
it("shows needed approvers before submission without granting roles",async()=>{
  const page=await open({blockers:["approvals"]});
  expect(page.container.textContent).toContain("ผู้อนุมัติคนอื่น");
  expect(page.find("gl-submit")).toBeFalsy();
  expect(elements(page.container).find(e=>e.getAttribute("href")==="/acl")).toBeTruthy();
  expect(page.fetcher).toHaveBeenCalledTimes(1);
});
it("does not allow the preparer to approve or review even if a command is advertised",async()=>{
  const page=await open({status:"in_review",prepared_by_me:true,actions:["review","approve","return"]});
  expect(page.container.textContent).toContain("คุณเป็นผู้ส่งตรวจ");
  for(const op of ["approve","review","return"])expect(page.find("gl-"+op)).toBeFalsy();
});
it("clears figures and does not resubmit after a stale final lock",async()=>{
  const page=await open({status:"closed",actions:["lock"]});
  const period=page.fetcher.mock.calls[0][0].split("=")[1];
  await page.click("gl-lock");
  const input=page.get("gl-lock-phrase");
  expect(page.get("gl-confirm").hasAttribute("disabled")).toBe(true);
  await fire(input,"onChange",{target:{value:lockPhrase(period)}});
  await page.click("gl-confirm");
  expect(page.fetcher).toHaveBeenCalledTimes(2);
  expect(JSON.parse(String(page.fetcher.mock.calls[1][1]?.body))).toEqual({period,action:"lock",version:"b".repeat(64)});
  expect(page.container.textContent).toContain("ข้อมูลงวดเปลี่ยน");
  expect(page.container.textContent).not.toContain("Synthetic");
  expect(page.find("gl-confirm")).toBeFalsy();
});
it("does not show numbers from a denied response",async()=>{
  const page=await open({actions:["submit"]},403);
  expect(page.container.textContent).toContain("ไม่มีสิทธิ์");
  expect(page.container.textContent).not.toContain("Synthetic");
  expect(page.find("gl-submit")).toBeFalsy();
});
it("confirms just the chosen approved document and never posts the whole batch",async()=>{
  const page=await open({actions:["post"],pending_documents:2,pending_items:[
    {id:"a",kind:"sales_invoice",number:"T-01",amount_satang:"12345678",day:"2000-01-01"},
    {id:"b",kind:"vendor_bill",number:"T-02",amount_satang:"5000",day:"2000-01-01"},
  ]});
  await page.click("gl-post-0");
  expect(page.fetcher).toHaveBeenCalledTimes(1);
  expect(page.container.textContent).toContain("123,456.78");
  await page.click("gl-confirm");
  expect(page.fetcher).toHaveBeenCalledTimes(2);
  const cmd=JSON.parse(String(page.fetcher.mock.calls[1][1]?.body));
  expect(cmd).toEqual({period:page.fetcher.mock.calls[0][0].split("=")[1],action:"post",
    version:"b".repeat(64),document_id:"a",document_kind:"sales_invoice"});
});
it.each([
  ["expense_claim","th","ใบเบิกค่าใช้จ่าย","ลงบัญชีเอกสาร","ลงบัญชีแล้ว"],
  ["expense_claim_reversal","th","ใบเบิกค่าใช้จ่าย","กลับรายการ","กลับรายการแล้ว"],
  ["expense_claim_reversal","en","Expense claim","Reverse posting","Posting reversed"],
])("confirms only one %s in %s",async(kind,locale,title,action,done)=>{
  const id="057aa1e7-71a3-4077-93c9-47709040d627";
  const page=await open({actions:["post"],pending_documents:1,pending_items:[
    {id,kind,number:"EXP-91",amount_satang:"125050"},
  ]},200,locale,{version:"c".repeat(64)});
  const period=page.fetcher.mock.calls[0][0].split("=")[1];
  const day=fiscalDates(period,12).monthEnd.split("-").reverse().join("/");
  expect(page.get("gl-post-0").textContent).toContain(action);
  await page.click("gl-post-0");
  const group=elements(page.container).find(e=>e.getAttribute("role")==="group")!;
  for(const text of [title,action,"EXP-91",day,"1,250.50 THB"])expect(group.textContent).toContain(text);
  expect(page.fetcher).toHaveBeenCalledTimes(1);
  const confirm=page.get("gl-confirm");
  expect(confirm.textContent).toContain(action);
  let release=()=>{};
  const resume=new Promise<void>(resolve=>{release=resolve});
  const respond=page.fetcher.getMockImplementation()!;
  page.fetcher.mockImplementationOnce(async(...args)=>{await resume;return respond(...args)});
  await page.click(confirm);
  await fire(confirm,"onClick");
  expect(page.fetcher).toHaveBeenCalledTimes(2);
  expect(JSON.parse(String(page.fetcher.mock.calls[1][1]?.body))).toEqual({
    action:"post",period,version:"b".repeat(64),document_id:id,document_kind:kind,
  });
  expect(page.container.textContent).not.toContain(done);
  await act(async()=>release());
  expect(page.container.textContent).toContain(done);
  expect(page.find("gl-post-0")).toBeFalsy();
  expect(page.find("gl-confirm")).toBeFalsy();
});
it.each(["unchanged version","still pending","conflict","refused"])("withholds reversal success when %s",async(kind)=>{
  const pending={actions:["post"],pending_documents:1,pending_items:[
    {id:"a",kind:"expense_claim_reversal",number:"EXP-91",amount_satang:"125050"},
  ]};
  const page=await open(pending,200,"en",kind==="still pending"?{...pending,version:"c".repeat(64)}:{});
  await page.click("gl-post-0");
  if(kind==="conflict"||kind==="refused")page.fetcher.mockResolvedValueOnce(json({},kind==="conflict"?409:422));
  await page.click("gl-confirm");
  expect(page.fetcher).toHaveBeenCalledTimes(2);
  expect(page.container.textContent).not.toContain("Posting reversed");
  expect(page.container.textContent.toLowerCase()).toContain("reload");
  expect(page.find("gl-post-0")).toBeFalsy();
  expect(page.find("gl-confirm")).toBeFalsy();
});
it("cannot post an unsupported document kind",async()=>{
  const page=await open({actions:["post"],pending_documents:1,pending_items:[
    {id:"a",kind:"bill_reversal",number:"T-01",amount_satang:"100",day:"2000-01-01"},
  ]});
  expect(page.find("gl-post-0")).toBeFalsy();
  expect(page.container.textContent).not.toContain("T-01");
});
it("confirms a cutoff separately from approval and immutable lock",async()=>{
  const page=await open({actions:["cutoff"]});
  await page.click("gl-cutoff");
  expect(page.fetcher).toHaveBeenCalledTimes(1);
  expect(page.container.textContent).toContain("ยังไม่อนุมัติงบหรือทำการล็อกถาวร");
  expect(page.find("gl-approve")).toBeFalsy();
  expect(page.find("gl-lock")).toBeFalsy();
  await page.click("gl-confirm");
  expect(page.fetcher).toHaveBeenCalledTimes(2);
  expect(JSON.parse(String(page.fetcher.mock.calls[1][1]?.body)).action).toBe("cutoff");
});
it("suppresses unreliable carry balances and printing when the prior year is outstanding",async()=>{
  const page=await open({blockers:["prior_year"]});
  await page.click("gl-tab-carry");
  expect(page.container.textContent).toContain("ยังยืนยันยอดยกไปไม่ได้");
  expect(elements(page.container).find(e=>e.tagName==="BUTTON"&&e.textContent==="ดูแบบพิมพ์")?.hasAttribute("disabled")).toBe(true);
});
it("keeps a historical annual close readable but never certifies an unverified transfer",async()=>{
  const page=await mountAiPage(<LedgerClosing org="org" manage/>,url=>{
    const period=url.split("=")[1], month=Number(period.slice(-2)), dates=fiscalDates(period,month);
    return json({
      org_id:"org",org_name:"Historic GL",scope:"gl",period,year_end_month:month,year_end:true,
      year_start:dates.start,period_end:dates.monthEnd,locked_through:dates.monthEnd,
      version:"c".repeat(64),cycle:1,approvals:0,required:1,reviewed:false,prepared_by_me:false,approved_by_me:false,
      status:"closed",actions:[],blockers:["legacy_lock"],tasks:[],balanced:true,pending_documents:0,pending_items:[],
      transfer_state:"unverified",profit_satang:"300",monthly_profit_satang:"300",retained_satang:"0",
      rows:[["1100","asset"],["4100","income"]].map(([code,kind],i)=>({
        code,kind,name:code,opening_satang:"0",balance_satang:i?"-300":"300",carry_satang:i?"-300":"300",
        debit_satang:i?"0":"300",credit_satang:i?"300":"0",ytd_debit_satang:i?"0":"300",ytd_credit_satang:i?"300":"0",
      })),
    });
  },()=>localStorage.setItem("obserp:locale","th"));
  expect(page.container.textContent).toContain("Historic GL");
  expect(page.container.textContent).toContain("ไม่พบหลักฐานยืนยัน");
  expect(page.container.textContent).not.toContain("หลังโอน");
  await page.click("gl-tab-carry");
  expect(page.container.textContent).not.toContain("4100");
  expect(elements(page.container).find(e=>e.tagName==="BUTTON"&&e.textContent==="ดูแบบพิมพ์")?.hasAttribute("disabled")).toBe(true);
  await page.click("gl-tab-income");
  expect(page.container.textContent).toContain("4100");
});
