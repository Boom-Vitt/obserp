DROP FUNCTION IF EXISTS public.accept_zaapi_event(uuid, jsonb, jsonb, text);
DROP FUNCTION IF EXISTS public.link_zaapi_conversation(uuid, text, uuid, uuid);
DROP FUNCTION IF EXISTS public.disconnect_zaapi(uuid);
DROP FUNCTION IF EXISTS public.save_zaapi_connection(uuid, text, text);

DROP TABLE IF EXISTS public.zaapi_webhook_events;
DROP TABLE IF EXISTS public.zaapi_conversation_links;
DROP TABLE IF EXISTS public.zaapi_connections;
DROP TABLE IF EXISTS public.crm_tag_links;
DROP TABLE IF EXISTS public.crm_tags;
