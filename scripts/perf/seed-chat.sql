-- Synthetic chat history for the click harness (docs/archive/perf/BASELINE.md), lane stack only: the seed has no chat at all.
-- 120 top-level messages in #ทั่วไป from the three demo members, 12 threads with 3-5 replies each, a few reactions.
-- Everyone has read everything, so opening the channel marks nothing. Idempotent: it does nothing if it already ran.
--
--   1. Open /chat once as the demo owner (this creates #ทั่วไป), for example with a 1-round harness run.
--   2. .local-stack/bin/psql -X -q -U postgres -d postgres \
--        -v ON_ERROR_STOP=1 < scripts/perf/seed-chat.sql
--
-- Run it before the "before" set and leave it in place for the "after" set, so both read the same rows.
do $$
declare
  org uuid := 'a0000000-0000-0000-0000-000000000001';
  ch uuid;
  authors uuid[] := array['b0000000-0000-0000-0000-000000000001','b0000000-0000-0000-0000-000000000002','b0000000-0000-0000-0000-000000000003']::uuid[];
  a uuid; root uuid; n int; r int; base timestamptz := now() - interval '3 days';
begin
  select id into ch from public.chat_channels where org_id = org and name = 'ทั่วไป' limit 1;
  if not exists (select 1 from auth.users where email = 'demo@boombignose.org' and id = authors[1]) then raise exception 'synthetic demo data only: the demo owner is missing'; end if;
  if ch is null then raise exception 'open /chat once first so the default channel exists'; end if;
  if exists (select 1 from public.chat_messages where channel_id = ch and body like 'perf-seed %') then return; end if;
  foreach a in array authors loop
    insert into public.chat_channel_members (org_id, channel_id, user_id) values (org, ch, a) on conflict do nothing;
  end loop;
  for n in 1..120 loop
    a := authors[1 + (n % 3)];
    insert into public.chat_messages (org_id, channel_id, author_id, body, created_at)
    values (org, ch, a, 'perf-seed ' || n || ' สวัสดีทีม ตรวจสอบใบเสนอราคาเลขที่ QT-' || (1000 + n) || ' แล้วนะ **ขอบคุณ** @everyone', base + n * interval '35 minutes')
    returning id into root;
    if n % 10 = 0 then
      for r in 1..(3 + n % 3) loop
        insert into public.chat_messages (org_id, channel_id, parent_id, author_id, body, created_at)
        values (org, ch, root, authors[1 + ((n + r) % 3)], 'perf-seed reply ' || n || '.' || r, base + n * interval '35 minutes' + r * interval '4 minutes');
      end loop;
    end if;
    if n % 7 = 0 then
      insert into public.chat_reactions (org_id, channel_id, message_id, user_id, emoji) values (org, ch, root, authors[1], '👍') on conflict do nothing;
      insert into public.chat_reactions (org_id, channel_id, message_id, user_id, emoji) values (org, ch, root, authors[2], '👍') on conflict do nothing;
    end if;
  end loop;
  -- Everyone has read it all, so opening the channel marks nothing (the common case).
  update public.chat_channel_members set last_read_at = now() where channel_id = ch;
end $$;
