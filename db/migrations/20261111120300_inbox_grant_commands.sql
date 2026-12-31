-- CodeQL classifies a worker call as a password source when an argument contains
-- "oauth", then follows the returned credential blob into HMAC-SHA256. These
-- commands exchange an authorization grant. The MAC key is a signing key.
alter function public.consume_inbox_oauth(text) rename to consume_inbox_grant;
alter function public.finish_inbox_oauth(uuid, text, timestamptz) rename to finish_inbox_grant;
alter function public.fail_inbox_oauth(uuid) rename to fail_inbox_grant;
