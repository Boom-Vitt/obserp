import { act, useState } from "react";
import { beforeEach, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import CommercialDocument from "../components/finance/CommercialDocument";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const id = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const owner = { authenticated:true, role:"owner", permissions:["finance:access"], user_id:"seller", session_id:"session", org_id:"org", operating_site:null };
const party = { name:"บริษัทตัวอย่าง", address:"ที่อยู่ตัวอย่าง", tax_id:"0000000000000", branch_code:"00000" };
const packet = {
  id, org_id:"org", number:"TX-1", issue_date:"2026-12-17", status:"paid", seller:party, buyer:party,
  lines:[
    {description:"สินค้า", quantity:"1", unit:"C62", unit_price_satang:10000, amount_satang:10000, tax_rate_bps:700},
    {description:"บริการ", quantity:"1", unit:"ครั้ง", unit_price_satang:5000, amount_satang:5000, tax_rate_bps:0},
  ], vat_by_rate:[{rateBps:700,baseSatang:10000,vatSatang:700},{rateBps:0,baseSatang:5000,vatSatang:0}],
  subtotal_satang:15000, discount_satang:0, prices_include_vat:false, vat_satang:700, total_satang:15700, net_satang:15700, wht_satang:0,
  payment_id:"verified", paid_on:"2026-12-18", paid_satang:15700, payment_method:"cash",
};
const address = {seller_postcode:"10100", building_number:"9/8", subdistrict_code:"100101", buyer_postcode:"10200"};
const registered = "2026-12-19T00:04";
const taxTime = "2026-12-17T15:36:07.123456+07:00";
const declaration = '<?xml version="1.0" encoding="UTF-8"?>\n';

// Vitest's fake DOM has no XML parser. Pair each synthetic document tree with its serialized bytes.
type XmlNode = {
  localName:string; namespaceURI:string; children:XmlNode[]; textContent:string;
  attributes:string[]; childNodes:XmlNode[]; getAttribute:(key:string)=>string|undefined; toString:()=>string;
};
function fixture(receipt:boolean) {
  const prefix = receipt ? "Receipt" : "TaxInvoice";
  const ns = "urn:etda:uncefact:data:standard:"+prefix;
  const rsm=ns+"_CrossIndustryInvoice:2", ram=ns+"_ReusableAggregateBusinessInformationEntity:2";
  function tag(name:string, content:string|XmlNode[], attrs:Record<string,string>={}):XmlNode {
    const children=typeof content==="string"?[]:content;
    const [kind,localName] = name.includes(":")?name.split(":"):["ram",name];
    return {localName, namespaceURI:kind==="rsm"?rsm:ram, children, childNodes:children,
      textContent:typeof content==="string"?content:"", attributes:Object.keys(attrs), getAttribute:k=>attrs[k],
      toString(){
        const open=kind+":"+this.localName;
        const attributes=Object.entries(attrs).map(([key,value])=>' '+key+'="'+value+'"').join("");
        return "<"+open+attributes+">"+(children.join("")||this.textContent)+"</"+open+">";
      },
    };
  }
  const amt=(name:string,value:string)=>tag(name,value,{currencyID:"THB"});
  const registeredAt=receipt?registered+":00+07:00":taxTime;
  const header=tag("rsm:ExchangedDocument",[
    tag("ID",receipt?"R/9":"TX-1"),tag("Name",receipt?"ใบเสร็จรับเงิน":"ใบกำกับภาษี"),tag("TypeCode",receipt?"T01":"388"),
    tag("IssueDateTime",registeredAt),tag("CreationDateTime",registeredAt),
  ]);
  const company=(seller:boolean)=>tag(seller?"SellerTradeParty":"BuyerTradeParty",[
    tag("Name",party.name),tag("SpecifiedTaxRegistration",[tag("ID",party.tax_id+party.branch_code,{schemeID:"TXID"})]),
    tag("PostalTradeAddress",[tag("PostcodeCode",seller?"10100":"10200"),tag("LineOne",party.address),
      ...(seller?[tag("CityName","1001"),tag("CitySubDivisionName","100101")]:[]),tag("CountryID","TH"),
      ...(seller?[tag("CountrySubDivisionID","10"),tag("BuildingNumber","9/8")]:[])]),
  ]);
  const tax=(i:number)=>tag("ApplicableTradeTax",[tag("TypeCode",i&&!receipt?"FRE":"VAT"),tag("CalculatedRate",i?"0.00":"7.00"),
    amt("BasisAmount",i?"50.00":"100.00"),amt("CalculatedAmount",i?"0.00":"7.00")]);
  const totals=tag("SpecifiedTradeSettlementHeaderMonetarySummation",[
    amt("LineTotalAmount","150.00"),amt("TaxBasisTotalAmount",receipt?"150.00":"100.00"),amt("TaxTotalAmount","7.00"),amt("GrandTotalAmount","157.00"),
  ]);
  const items=packet.lines.map((line,i)=>tag("IncludedSupplyChainTradeLineItem",[
    tag("AssociatedDocumentLineDocument",[tag("LineID",String(i+1))]),tag("SpecifiedTradeProduct",[tag("Name",line.description)]),
    tag("SpecifiedLineTradeAgreement",[tag("GrossPriceProductTradePrice",[amt("ChargeAmount",i?"50.00":"100.00")])]),
    tag("SpecifiedLineTradeDelivery",[tag("BilledQuantity","1",{unitCode:i?"E48":"C62"})]),
    tag("SpecifiedLineTradeSettlement",[tax(i),tag("SpecifiedTradeSettlementLineMonetarySummation",[
      amt("TaxTotalAmount",i?"0.00":"7.00"),amt("NetLineTotalAmount",i?"50.00":"100.00"),amt("NetIncludingTaxesLineTotalAmount",i?"50.00":"107.00"),
    ])]),
  ]));
  const seller=company(true);
  const transaction=tag("rsm:SupplyChainTradeTransaction",[
    tag("ApplicableHeaderTradeAgreement",[seller,company(false)]),tag("ApplicableHeaderTradeDelivery",[]),
    tag("ApplicableHeaderTradeSettlement",[tag("InvoiceCurrencyCode","THB"),tax(0),tax(1),totals]),...items,
  ]);
  const namespaces={"xmlns:rsm":rsm,"xmlns:ram":ram};
  const root=tag("rsm:"+prefix+"_CrossIndustryInvoice",[
    tag("rsm:ExchangedDocumentContext",[tag("GuidelineSpecifiedDocumentContextParameter",[tag("ID","ER3-2560",{schemeAgencyID:"ETDA",schemeVersionID:"v2.0"})])]),
    header,transaction,
  ],namespaces);
  return {root,header,transaction,totals,items,seller,namespaces};
}
const documents = new Map<string,XmlNode>();
const parse = vi.fn((xml:string, type:string)=>{
  const element=type==="application/xml" && documents.get(xml);
  return {documentElement:element,getElementsByTagNameNS:()=>element?[]:[{localName:"parsererror"}]};
});
beforeEach(()=>{
  documents.clear();
  parse.mockClear();
  vi.stubGlobal("DOMParser",class { parseFromString=parse });
  vi.spyOn(Date,"now").mockReturnValue(Date.parse("2026-12-18T17:04:20Z"));
});
async function digest(xml:string) {
  const hash = await crypto.subtle.digest("SHA-256",new TextEncoder().encode(xml));
  return Array.from(new Uint8Array(hash), byte=>byte.toString(16).padStart(2,"0")).join("");
}
async function file(receipt:boolean,edit?:(f:ReturnType<typeof fixture>)=>void) {
  const doc = fixture(receipt);
  edit?.(doc);
  const xml=declaration+doc.root;
  documents.set(xml,doc.root);
  const sha256=await digest(xml);
  return {id, org_id:"org", kind:receipt?"receipt":"tax", number:receipt?"R/9":packet.number,
    issue_date:receipt?registered.slice(0,10):packet.issue_date, total_satang:15700, vat_satang:700, status:"awaiting_signature", sha256, xml};
}

async function preview(kind="tax", patch:Partial<SessionInfo>={},locale="th",snapshot=packet) {
  const data = await file(kind==="receipt");
  let respond = ():Response|Promise<Response> => json(data);
  let change!: (session: SessionInfo)=>void;
  function Screen(){
    const [session,set] = useState<SessionInfo>({...owner,...patch});
    change = set;
    return <AuthContext.Provider value={{session,status:"authenticated",ready:true,signOut:async()=>{},landing:false,clearLanding:()=>{}}}>
      <CommercialDocument id={id} type="invoice"/>
    </AuthContext.Provider>;
  }
  const source=kind==="receipt"?{...snapshot,buyer:{...snapshot.buyer,tax_id:undefined},seller:{...snapshot.seller,tax_id:undefined}}:snapshot;
  const ui = await mountAiPage(<Screen/>,url=>url.endsWith("/print?kind="+kind) ? json({...source,kind}) : respond(),
    ()=>localStorage.setItem("obserp:locale",locale));
  const doc = ui.win.document;
  const create = doc.createElement.bind(doc);
  doc.createElement = tag=>Object.assign(create(tag),{open:false,showModal(){this.open=true},close(){this.open=false}});
  await ui.click("open-form-"+kind);
  const dialog=()=>elements(doc.body).find(el=>el.nodeName==="DIALOG");
  const find = (tag:string) => elements(dialog() ?? doc.body).find(el=>el.nodeName===tag);
  const field=(name:string)=>elements(doc.body).find(el=>(el.getAttribute("name") ?? (el as {name?:string}).name)===name)!;
  const edit=(name:string,value:string)=>fire(field(name),"onChange",{target:{value},currentTarget:{value}});
  const expand = async ()=>{
    const details = find("DETAILS")!;
    expect(details?.textContent).toContain(kind==="receipt"?"e-Receipt":"e-Tax Invoice");
    await fire(details,"onToggle",{currentTarget:{open:true}});
  };
  const open = async ()=>{
    await expand();
    for(const [name,value] of Object.entries(address))await edit(name,value);
    expect(field("unit-0").hasAttribute("disabled")).toBe(true);
    expect(field("tax-0").hasAttribute("disabled")).toBe(true);
    expect(field("unit-1").hasAttribute("disabled")).toBe(false);
    await edit("unit-1","E48");
  };
  const confirm = ()=>fire(field("receipt_reconciled"),"onChange",{target:{checked:true}});
  const submitButton=()=>elements(doc.body).find(el=>el.getAttribute("type")==="submit")!;
  const review = ()=>fire(field("privacy_review"),"onChange",{target:{checked:true}});
  const submit = async ()=>{await review();await ui.click(submitButton())};
  return { ...ui, data, expand, open, find, field, edit, confirm, review, submitButton, submit, change, respond:(f:typeof respond)=>{respond=f} };
}

it("requires a human check for patient or personal data and invalidates it on edits",async()=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  await ui.review();
  expect(ui.submitButton().hasAttribute("disabled")).toBe(false);
  await ui.edit("building_number","123");
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});

it("keeps preparation out of ordinary invoices",async()=>{
  expect((await preview("invoice")).find("DETAILS")).toBeUndefined();
});
it.each([{role:"admin",roles:["owner"]},{permissions:[]},{role:undefined},{operating_site:undefined},{bot_only_mode:true}])("requires a primary owner with finance access %j",async patch=>{
  expect((await preview("receipt",patch)).find("DETAILS")).toBeUndefined();
});
it("preserves source units, requires a zero-rate decision, verifies UTF-8 and revokes edited results",async()=>{
  const ui=await preview();
  await ui.open();
  expect(ui.find("BUTTON")?.textContent).toBe("ปิด");
  expect(ui.find("FORM")?.textContent).toContain("ยกเว้น");
  expect(elements(ui.find("FORM")!).find(el=>el.getAttribute("type")==="submit")?.hasAttribute("disabled")).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
  await ui.edit("tax-1","FRE");
  const made=vi.spyOn(URL,"createObjectURL");
  const revoked=vi.spyOn(URL,"revokeObjectURL");
  await ui.submit();
  const [url,init]=ui.fetcher.mock.calls[1];
  expect(url).toBe("/api/v2/finance/invoices/"+id+"/etax");
  expect(init).toMatchObject({method:"POST",cache:"no-store"});
  expect(JSON.parse(String(init!.body))).toEqual({...address,org_id:"org",kind:"tax",expected_number:"TX-1",
    lines:[{unit_code:"C62",tax_type:"VAT"},{unit_code:"E48",tax_type:"FRE"}]});
  const link=ui.find("A")!;
  expect(link.getAttribute("download")).toMatch(/^[-\w]+unsigned[-\w]*\.xml$/);
  expect(await (made.mock.calls[0][0] as Blob).text()).toBe(ui.data.xml);
  expect(ui.find("DETAILS")!.textContent).toContain(ui.data.sha256);
  expect(ui.find("ARTICLE")!.textContent).not.toContain("SHA-256");
  await ui.edit("building_number","12");
  expect(ui.find("A")).toBeUndefined();
  expect(revoked).toHaveBeenCalledWith(link.getAttribute("href"));
});
it("hands verified XML to the Mac save panel only on a trusted click and keeps browser downloads intact",async()=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  await ui.submit();
  const link=ui.find("A")!;
  const preventDefault=vi.fn();
  expect(link.getAttribute("data-sha256")).toBe(ui.data.sha256);
  expect(link.getAttribute("href")).toMatch(/^blob:/);
  await fire(link,"onClick",{isTrusted:true,preventDefault});
  expect(preventDefault).not.toHaveBeenCalled();
  const postMessage=vi.fn();
  Object.assign(ui.win,{webkit:{messageHandlers:{obserpSaveEtax:{postMessage}}}});
  await fire(link,"onClick",{isTrusted:false,preventDefault});
  expect(postMessage).not.toHaveBeenCalled();
  await fire(link,"onClick",{isTrusted:true,preventDefault});
  expect(preventDefault).toHaveBeenCalledTimes(2);
  expect(postMessage).toHaveBeenCalledExactlyOnceWith(ui.data.xml);
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
});
it("requires registered Thai issuance and reconciliation with the verified payment, independently of the payment day",async()=>{
  const ui=await preview("receipt",{},"en");
  await ui.open();
  await ui.edit("tax-1","VAT");
  await ui.edit("receipt_number","R/9");
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  expect(ui.field("receipt_issued_at")).toHaveProperty("type","datetime-local");
  expect(ui.field("receipt_issued_at").getAttribute("min")).toBe("2026-12-18T00:00");
  expect(ui.field("receipt_issued_at").getAttribute("max")).toBe(registered);
  expect(ui.find("FORM")!.textContent).toContain("18/12/2026");
  expect(ui.find("FORM")!.textContent).toContain("verified");
  expect(ui.find("FORM")!.textContent).toContain("uniqueness");
  expect(ui.find("FORM")!.textContent).toContain("sync");
  for(const invalid of ["2026-12-17T23:59","2026-12-19T00:05","2026-12-18T24:00","2026-12-18T12:10:30",""]) {
    await ui.edit("receipt_issued_at",invalid);
    expect(ui.field("receipt_reconciled").hasAttribute("disabled")).toBe(true);
    expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
    await fire(ui.find("FORM")!,"onSubmit",{preventDefault(){}});
  }
  await ui.edit("receipt_issued_at",registered);
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  await ui.confirm();
  await ui.review();
  expect(ui.submitButton().hasAttribute("disabled")).toBe(false);
  await ui.edit("receipt_number","R/10");
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  await ui.confirm();
  await ui.edit("receipt_issued_at","2026-12-18T00:00");
  expect(ui.field("receipt_reconciled").hasAttribute("disabled")).toBe(false);
  expect(ui.submitButton().hasAttribute("disabled")).toBe(true);
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});
it("also uses the invoice day as a lower bound for a prepayment",async()=>{
  const ui=await preview("receipt",{},"en",{...packet,issue_date:"2026-12-19"});
  await ui.open();
  expect(ui.field("receipt_issued_at").getAttribute("min")).toBe("2026-12-19T00:00");
  await ui.edit("receipt_number","R/9");
  await ui.edit("receipt_issued_at","2026-12-18T23:59");
  expect(ui.field("receipt_reconciled").hasAttribute("disabled")).toBe(true);
});
it("matches the net XML unit price when the source price includes VAT",async()=>{
  const ui=await preview("tax",{},"en",{...packet,prices_include_vat:true,subtotal_satang:15700,
    lines:[{...packet.lines[0],quantity:"1.000",unit_price_satang:10700,amount_satang:10700},packet.lines[1]]});
  await ui.open();
  await ui.edit("tax-1","FRE");
  await ui.submit();
  expect(ui.find("A")).toBeDefined();
});
it("rejects matched metadata and totals when the lines add up to a different amount",async()=>{
  const ui=await preview("tax",{},"en",{...packet,vat_satang:699,total_satang:15699,net_satang:15699,
    vat_by_rate:[{...packet.vat_by_rate[0],vatSatang:699},packet.vat_by_rate[1]]});
  await ui.open();
  await ui.edit("tax-1","FRE");
  const data=await file(false,({totals})=>{
    totals.children[2].textContent="6.99";
    totals.children[3].textContent="156.99";
  });
  ui.respond(()=>json({...data,vat_satang:699,total_satang:15699}));
  await ui.submit();
  expect(!!ui.find("A")).toBe(false);
});
it("binds the receipt to its own registered number, issuance minute and payment, clearing access on edits and scope loss",async()=>{
  const ui=await preview("receipt",{operating_site:"A"});
  await ui.open();
  await ui.edit("tax-1","VAT");
  await ui.edit("receipt_number","tx-1");
  expect(!!ui.field("receipt_issued_at")).toBe(true);
  await ui.edit("receipt_issued_at",registered);
  expect(ui.field("receipt_reconciled").hasAttribute("disabled")).toBe(true);
  await ui.edit("receipt_number","R/9");
  await ui.confirm();
  ui.respond(()=>json({...ui.data, issue_date:packet.paid_on}));
  await ui.submit();
  expect(ui.find("A")).toBeUndefined();
  expect(JSON.parse(String(ui.fetcher.mock.calls[1][1]!.body))).toMatchObject({kind:"receipt",receipt_number:"R/9",payment_id:"verified",
    expected_number:"TX-1",receipt_issued_at:"2026-12-19T00:04:00+07:00"});
  const wrongMinute=await file(true,({header})=>{
    header.children[3].textContent=header.children[4].textContent="2026-12-19T00:03:00+07:00";
  });
  ui.respond(()=>json(wrongMinute));
  await ui.submit();
  expect(ui.find("A")).toBeUndefined();
  ui.respond(()=>json(ui.data));
  await ui.submit();
  expect(ui.find("A")!.getAttribute("download")).toMatch(/^e-receipt-2026-12-19-[a-f0-9]{12}-unsigned\.xml$/);
  expect(ui.find("DETAILS")!.textContent).toContain("19/12/2026");
  expect(ui.find("DETAILS")!.textContent).not.toContain(party.tax_id);
  const revoke=vi.spyOn(URL,"revokeObjectURL");
  await ui.edit("receipt_issued_at","2026-12-18T12:00");
  expect(ui.find("A")).toBeUndefined();
  expect(revoke).toHaveBeenCalledOnce();
  await ui.edit("receipt_issued_at",registered);
  await ui.confirm();
  await ui.submit();
  expect(ui.find("A")).toBeDefined();
  await act(async()=>ui.change({...owner,permissions:[]}));
  expect(ui.find("DETAILS")).toBeUndefined();
  expect(revoke).toHaveBeenCalledTimes(2);
});
it("rejects well-hashed XML that contradicts the preview, omits fields or contains duplicates",async()=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  const make=vi.spyOn(URL,"createObjectURL");
  const cases:Record<string,(doc:ReturnType<typeof fixture>)=>void>={
    empty:({root})=>{root.children.splice(0);root.textContent="ทดสอบ"},
    namespace:({root,namespaces})=>{root.namespaceURI=namespaces["xmlns:rsm"]="urn:other"},
    aggregate:({header,namespaces})=>{header.children[0].namespaceURI=namespaces["xmlns:ram"]="urn:other"},
    missing:({header})=>header.children.splice(2,1),
    duplicate:({header})=>header.children.unshift(header.children[0]),
    number:({header})=>{header.children[0].textContent="TX-2"},
    type:({header})=>{header.children[2].textContent="T01"},
    date:({header})=>{header.children[3].textContent=header.children[4].textContent="2026-12-18T00:00:01+07:00"},
    time:({header})=>{header.children[3].textContent=header.children[4].textContent="2026-12-17T25:00:00+07:00"},
    zone:({header})=>{header.children[3].textContent=header.children[4].textContent="2026-12-17T08:36:07Z"},
    created:({header})=>{header.children[3].textContent="2026-12-17T00:00:00+07:00"},
    seller:({seller})=>{seller.children[0].textContent="บริษัทอื่น"},
    vat:({totals})=>{totals.children[2].textContent="6.99"},
    total:({totals})=>{totals.children[3].textContent="157.01"},
    malformedAmount:({totals})=>{totals.children[3].textContent="157.00extra"},
    lines:({transaction})=>transaction.children.pop(),
    product:({items})=>{items[0].children[1].children[0].textContent="changed"},
    quantity:({items})=>{items[1].children[3].children[0].textContent="9"},
    exemption:({items})=>{items[1].children[4].children[0].children[0].textContent="VAT"},
  };
  for (const [label,edit] of Object.entries(cases)) {
    const data=await file(false,edit);
    expect(data.xml,label).not.toBe(ui.data.xml);
    ui.respond(()=>json(data));
    await ui.submit();
    expect(!!ui.find("A"),label).toBe(false);
  }
  expect(make).not.toHaveBeenCalled();
});
it("rejects DTDs and processing instructions before parsing, then fails closed on parser errors",async()=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  for(const raw of ['<!DOCTYPE root [<!ENTITY value "1">]>','<?xml-stylesheet type="text/xsl" href="invalid"?>',"<broken>"]) {
    const xml=ui.data.xml.replace(declaration,declaration+raw);
    const sha256=await digest(xml);
    ui.respond(()=>json({...ui.data,xml,sha256}));
    await ui.submit();
    expect(ui.find("A")).toBeUndefined();
    expect(parse).toHaveBeenCalledTimes(raw==="<broken>"?1:0);
  }
});
it("rejects stale, mismatched or unverifiable responses and never renders server error details",async()=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  for(const patch of [{id:"other"},{kind:"receipt"},{org_id:"other"},{number:"changed"},{total_satang:1},{vat_satang:"700"},
    {status:"signed"},{xml:"changed"},{sha256:"0".repeat(64)}]){
    ui.respond(()=>json({...ui.data,...patch}));
    await ui.submit();
    expect(ui.find("A")).toBeUndefined();
  }
  ui.respond(()=>json(ui.data,202));
  await ui.submit();
  expect(ui.find("A")).toBeUndefined();
  ui.respond(()=>json({error:"etax_party",message:"sensitive error"},422));
  await ui.submit();
  expect(ui.find("DETAILS")!.textContent).not.toContain("sensitive error");
  expect(elements(ui.find("DETAILS")!).some(el=>el.getAttribute("role")==="alert")).toBe(true);
});
it("explains unavailable verification before collecting fields or requesting XML",async()=>{
  const ui=await preview("tax",{},"en");
  vi.stubGlobal("crypto",{});
  await ui.expand();
  expect(ui.find("DETAILS")?.textContent).toContain("SHA-256");
  expect(ui.find("FORM")).toBeUndefined();
  expect(ui.fetcher).toHaveBeenCalledTimes(1);
});
it.each(["close","edit","permission change"])("drops a pending download on %s",async trigger=>{
  const ui=await preview();
  await ui.open();
  await ui.edit("tax-1","FRE");
  let finish!: (r:Response)=>void;
  ui.respond(()=>new Promise<Response>(resolve=>{finish=resolve}));
  const make=vi.spyOn(URL,"createObjectURL");
  await ui.submit();
  if(trigger==="edit")await ui.edit("building_number","14");
  else if(trigger==="close")await ui.click(ui.find("BUTTON")!);
  else await act(async()=>ui.change({...owner,permissions:[]}));
  if(trigger!=="edit")expect(ui.find("DETAILS")).toBeUndefined();
  expect(ui.fetcher.mock.calls[1][1]?.signal?.aborted).toBe(true);
  finish(json(ui.data));
  await settle();
  expect(make).not.toHaveBeenCalled();
});
