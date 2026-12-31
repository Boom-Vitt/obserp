import { expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { documentPacket, missingEvidence, type FormKind } from "../components/finance/documentPacket";
import { Paper, pageCuts } from "../components/finance/CommercialDocument";

const person={ name:"ทดสอบ <script>", address:"ที่อยู่สมมติ", branch_code:"00000", tax_id:"0000000000000" };
const raw = {
  id:"doc", org_id:"firm", kind:"quote", status:"draft", number:"Q1", seller:person, buyer:person,
  issue_date:"2026-12-31", valid_until:"2027-01-04",
  lines:[{ description:"วัสดุ", unit:"ชุด", unit_price_satang:5001, quantity:"1.500", amount_satang:"7502", tax_rate_bps:700 }],
  subtotal_satang:7502,discount_satang:2,total_satang:8025,vat_satang:525,wht_satang:0,net_satang:8025,
  vat_by_rate:[{rateBps:700,baseSatang:7500,vatSatang:525}],prices_include_vat:false,
};
const parse=(p:unknown,kind:FormKind="quote")=>documentPacket(p,kind,"doc","firm");
it.each(["quote","invoice","tax","receipt"] as const)("prints %s with exact dates and amounts",kind=>{
 const p=parse({...raw,kind,status:kind==="quote"?"draft":"paid",payment_id:"private-proof",paid_on:"2027-01-02",paid_satang:8025,payment_method:"cash"},kind);
 const html=renderToStaticMarkup(<Paper p={p}/>);
 expect(missingEvidence(p)).toEqual([]);
 expect(html).toContain("฿80.25");
 expect(html).toContain("31/12/2026");
 expect(html.includes("private-proof")).toBe(kind==="receipt");
 expect(html).not.toContain("<script>");
 if(kind==="quote")expect(html).toContain("DRAFT");
 if(kind==="receipt")expect(html).toContain("02/01/2027");
});
it("refuses ambiguous or stale money, scope and timestamps",()=>{
 for(const invalid of [{id:"other"},{org_id:"other"},{kind:"tax"},{lines:[]},{discount_satang:null},{issue_date:"2026-02-31"},{total_satang:9007199254740992},{vat_satang:"5.25"},{vat_by_rate:[]},{lines:[{...raw.lines[0],quantity:"1.4"}]}]){
   expect(()=>parse({...raw,...invalid})).toThrow();
 }
 expect(()=>parse({...raw,kind:"receipt",status:"paid",paid_satang:10},"receipt")).toThrow();
 const p=parse({...raw,kind:"tax",status:"sent",buyer:{name:"buyer"}},"tax");
 expect(missingEvidence(p)).toHaveLength(3);
});
it("keeps the final line with totals and refuses oversize rows",()=>{
 expect(pageCuts([40,40,20],100,25)).toEqual([2,3]);
 expect(pageCuts([40,30,5],100,25)).toEqual([3]);
 expect(()=>pageCuts([102],100,20)).toThrow();
});


it("uses a scoped draft label, never a generated ID or invented buyer",()=>{
  const p=parse({...raw,number:"DRAFT-QUO-aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",buyer:{name:""}});
  expect(p.number).toBe("ยังไม่ออกเลขเอกสาร");
  expect(missingEvidence(p)).toEqual(["ชื่อผู้ซื้อ"]);
});
