## สรุป / Summary

อธิบายสิ่งที่เปลี่ยนและผลที่ผู้ใช้จะเห็น / Describe the change and resulting behavior.

## ทำไม / Why

ปัญหาที่แก้และเหตุผลที่เลือกวิธีนี้ / Explain the problem and why this approach fits.

Fixes #

## ภาพหน้าจอ / Screenshots

ใช้ข้อมูล seed สมมติเท่านั้น ห้ามใช้ข้อมูลบริษัท ลูกค้า หรือเสียงสนทนาจริง
/ Use fake seed data only. Never include real company data, customer data, or call recordings.
ถ้าไม่เกี่ยวกับหน้าจอ ให้ระบุ N/A / Use N/A when there is no visual change.

## หลักฐานการทดสอบ / Test evidence

ติ๊กเฉพาะระบบที่ทดสอบจริง ระบุรุ่นระบบ คำสั่ง ผลลัพธ์ และขั้นตอนที่ลอง
ระบบที่ไม่ได้ทดสอบให้ระบุเหตุผล / Check only platforms actually tested. Give the OS version,
commands, results, and manual steps. Explain untested platforms.

- [ ] Windows:
- [ ] macOS:
- [ ] Linux:
- [ ] iOS:

คำสั่งที่รันและผลลัพธ์ / Commands run and results:

```text

```

## การย้ายข้อมูล / Migration notes

ระบุไฟล์ DB migration, data backfill, ผลต่อ RLS และลำดับการอัปเกรด หรือ N/A
/ List DB migrations, data backfills, RLS changes, and upgrade order, or write N/A.

## ความเสี่ยงและการย้อนกลับ / Risk & rollback

- ระดับ / Level: Low / Medium / High
- ผลกระทบและวิธีย้อนกลับ รวมถึงข้อมูลที่กู้คืนไม่ได้ / Impact and rollback steps, including any irreversible data change:

## รายการตรวจ / Checklist

- [ ] ไม่มี secrets หรือข้อมูลจริง / No secrets or real company or customer data.
- [ ] เพิ่มหรือปรับ tests ตามพฤติกรรมที่เปลี่ยน หรืออธิบาย N/A / Add or update tests for changed behavior, or explain N/A.
- [ ] ตรวจข้อความไทยว่าไม่ล้นหรือตัดคำผิด หรือระบุ N/A / Check Thai text for overflow and wrapping, or state N/A.
- [ ] อ่านและยอมรับ [CLA.md](https://github.com/Boom-Vitt/obserp/blob/main/CLA.md) สำหรับ PR นี้ มีอำนาจให้สิทธิ์ตาม CLA รวมถึงการเปลี่ยนสัญญาอนุญาตโดย BoomBigNose Group Co., Ltd. / I have read and agree to the CLA for this PR and have authority to grant its rights, including relicensing by BoomBigNose Group Co., Ltd.
- [ ] เปิดเผยแหล่งที่มาและสัญญาอนุญาตของงานบุคคลที่สาม / Disclose third-party sources and licenses.
