-- Sessions GoTrue created before the native cutover have no expiry: the Supabase
-- [auth.sessions] timebox was never set. Every session check reads a missing expiry
-- as "never ends", so those rows stay live forever. Native sign-in always sets 24 hours
-- (internal/nativeauth/service.go), so give the old rows the same bound. A row without
-- a creation time ends now. obserpd revokes their refresh tokens at the next sign-in.
update auth.sessions
set not_after = coalesce(created_at + interval '24 hours', now())
where not_after is null;
