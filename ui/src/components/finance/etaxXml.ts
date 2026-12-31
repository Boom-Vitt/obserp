import type { DocumentPacket } from "./documentPacket";

type Preparation = {
  seller_postcode:string; building_number:string; subdistrict_code:string; buyer_postcode:string;
  lines:{unit_code:string; tax_type:string}[];
  receipt_number?:string; receipt_issued_at?:string;
};

function check(ok:unknown):asserts ok {
  if(!ok)throw new Error("XML does not match the selected document");
}

function value(node:Element, attrs:Record<string,string>={}) {
  check(!node.children.length && node.textContent && node.attributes.length===Object.keys(attrs).length &&
    Object.entries(attrs).every(([name,v])=>node.getAttribute(name)===v));
  return node.textContent;
}

const decimal=(n:bigint)=>String(n/100n)+"."+String(n%100n).padStart(2,"0");
const amount=(node:Element,n:bigint)=>check(value(node,{currencyID:"THB"})===decimal(n));

// Accept only the compact, unsigned ETDA v2 structure emitted by internal/etax/xml.go.
export function verifyEtaxXml(xml:string,p:DocumentPacket,input:Preparation) {
  const declaration='<?xml version="1.0" encoding="UTF-8"?>\n';
  // No DTD, entity declarations or processing instructions may reach the parser.
  check(xml.startsWith(declaration) && !xml.includes("<!") && !xml.includes("<?",declaration.length));
  const doc=new DOMParser().parseFromString(xml,"application/xml");
  const root=doc.documentElement;
  const receipt=p.kind==="receipt";
  const prefix=receipt?"Receipt":"TaxInvoice";
  const ns="urn:etda:uncefact:data:standard:"+prefix;
  const rsm=ns+"_CrossIndustryInvoice:2", ram=ns+"_ReusableAggregateBusinessInformationEntity:2";
  check(!doc.getElementsByTagNameNS("*","parsererror").length && root.localName===prefix+"_CrossIndustryInvoice" &&
    root.namespaceURI===rsm && root.attributes.length===2 && root.getAttribute("xmlns:rsm")===rsm && root.getAttribute("xmlns:ram")===ram);

  function parts(parent:Element,...names:string[]) {
    const children=Array.from(parent.children);
    check((parent===root || !parent.attributes.length) && parent.childNodes.length===names.length && children.length===names.length &&
      children.every((el,i)=>el.localName===names[i] && el.namespaceURI===(parent===root?rsm:ram)));
    return children;
  }

  const [context,header,trade]=parts(root,"ExchangedDocumentContext","ExchangedDocument","SupplyChainTradeTransaction");
  const [guide]=parts(context,"GuidelineSpecifiedDocumentContextParameter");
  check(value(parts(guide,"ID")[0],{schemeAgencyID:"ETDA",schemeVersionID:"v2.0"})==="ER3-2560");
  const [number,name,type,issued,created]=parts(header,"ID","Name","TypeCode","IssueDateTime","CreationDateTime");
  const stamp=value(issued);
  check(value(number)===(receipt?input.receipt_number:p.number) && value(type)===(receipt?"T01":"388") &&
    value(name)===(receipt?"ใบเสร็จรับเงิน":"ใบกำกับภาษี") && stamp===value(created) &&
    (receipt?stamp===input.receipt_issued_at:stamp.slice(0,10)===p.issue_date &&
      /^T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d{1,9})?\+07:00$/.test(stamp.slice(10))));

  const [agreement,delivery,settlement,...items]=parts(trade,"ApplicableHeaderTradeAgreement","ApplicableHeaderTradeDelivery",
    "ApplicableHeaderTradeSettlement",...p.lines.map(()=>"IncludedSupplyChainTradeLineItem"));
  parts(delivery);
  const sub=input.subdistrict_code;
  parts(agreement,"SellerTradeParty","BuyerTradeParty").forEach((node,i)=>{
    const party=i?p.buyer:p.seller;
    const [name,registration,address]=parts(node,"Name","SpecifiedTaxRegistration","PostalTradeAddress");
    const id=value(parts(registration,"ID")[0],{schemeID:"TXID"});
    // Receipt previews intentionally omit the first 13 digits.
    check(value(name)===party.name && /^\d{18}$/.test(id) && id.slice(13)===party.branch_code &&
      (receipt || id.slice(0,13)===party.tax_id));
    const [postcode,line,...location]=parts(address,"PostcodeCode","LineOne",...(i?["CountryID"]:
      ["CityName","CitySubDivisionName","CountryID","CountrySubDivisionID","BuildingNumber"]));
    check(value(postcode)===(i?input.buyer_postcode:input.seller_postcode) && value(line)===party.address);
    const expected=i?["TH"]:[sub.slice(0,4),sub,"TH",sub.slice(0,2),input.building_number];
    check(location.every((el,j)=>value(el)===expected[j]));
  });

  const groups=[{kind:"VAT",rate:700},{kind:"VAT",rate:0},{kind:"FRE",rate:0}].map(g=>({...g,net:0n,vat:0n}));
  function tax(node:Element,group:typeof groups[number]) {
    const [kind,rate,basis,vat]=parts(node,"TypeCode","CalculatedRate","BasisAmount","CalculatedAmount");
    check(value(kind)===group.kind && value(rate)===decimal(BigInt(group.rate)));
    amount(basis,group.net);
    amount(vat,group.vat);
  }
  items.forEach((item,i)=>{
    const line=p.lines[i], choice=input.lines[i];
    const [doc,product,price,delivery,settlement]=parts(item,"AssociatedDocumentLineDocument","SpecifiedTradeProduct",
      "SpecifiedLineTradeAgreement","SpecifiedLineTradeDelivery","SpecifiedLineTradeSettlement");
    const count=BigInt(Number(line.quantity));
    check(value(parts(doc,"LineID")[0])===String(i+1) && value(parts(product,"Name")[0])===line.description &&
      value(parts(delivery,"BilledQuantity")[0],{unitCode:choice.unit_code})===String(count));
    const group=groups.find(g=>g.kind===choice.tax_type && g.rate===line.tax_rate_bps);
    check(group);
    const posted=BigInt(line.amount_satang), rate=BigInt(group.rate);
    const divisor=10000n+(p.prices_include_vat?rate:0n);
    const vat=(posted*rate+divisor/2n)/divisor;
    const net=p.prices_include_vat?posted-vat:posted;
    check(net%count===0n);
    const [unit]=parts(price,"GrossPriceProductTradePrice");
    amount(parts(unit,"ChargeAmount")[0],net/count);
    const [lineTax,summary]=parts(settlement,"ApplicableTradeTax","SpecifiedTradeSettlementLineMonetarySummation");
    tax(lineTax,{...group,net,vat});
    const [taxTotal,base,total]=parts(summary,"TaxTotalAmount","NetLineTotalAmount","NetIncludingTaxesLineTotalAmount");
    amount(taxTotal,vat);
    amount(base,net);
    amount(total,net+vat);
    group.net+=net;
    group.vat+=vat;
  });
  const active=groups.filter(g=>g.net>0n);
  const [currency,...fields]=parts(settlement,"InvoiceCurrencyCode",...active.map(()=>"ApplicableTradeTax"),"SpecifiedTradeSettlementHeaderMonetarySummation");
  check(value(currency)==="THB");
  active.forEach((g,i)=>tax(fields[i],g));
  const lineNet=active.reduce((sum,g)=>sum+g.net,0n);
  const lineVat=active.reduce((sum,g)=>sum+g.vat,0n);
  check(lineVat===BigInt(p.vat_satang) && lineNet+lineVat===BigInt(p.total_satang));
  const [net,basis,vat,gross]=parts(fields[active.length],"LineTotalAmount","TaxBasisTotalAmount","TaxTotalAmount","GrandTotalAmount");
  amount(net,lineNet);
  amount(basis,groups[0].net+groups[1].net);
  amount(vat,lineVat);
  amount(gross,lineNet+lineVat);
}
