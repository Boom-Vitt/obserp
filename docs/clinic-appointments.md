# Clinic appointments

The Appointments module books existing clients against practitioner and room calendars. A practitioner is a workspace member with the Practitioner role. Owners and admins manage services, slot length, weekly hours, closure dates, and reminder timing. Clinic staff and practitioners can book and record attendance. The database checks module access and workspace scope for every command.

Day and week views use Bangkok time. Bookings cannot overlap the same practitioner or room. Adjacent bookings are allowed. A clinic holiday closes all resources for a date. A practitioner or room day off closes only that resource. Move or cancel affected bookings before adding a closure. Closure dates in the selected calendar window are listed in setup.

## Repeats, waiting list, and attendance

A booking can have one to twelve weekly occurrences, including the first. The database saves all occurrences in one transaction. Any conflict or closure rejects the whole series. Reschedule and cancel affect the selected occurrence only. Slot duration stays the length booked originally.

The waiting list records a client, service, and optional preferred practitioner. Entries appear in creation order. Choose a free time to book an entry through the normal booking checks. Booking consumes the entry atomically. Removing an entry does not create or cancel an appointment. Search all clients queries the database, including clients outside the initial 500 choices.

After the start time, a booked appointment can be marked Completed or No-show. These are final attendance states and remain visible on the calendar. Future bookings cannot be marked attended. Cancelled bookings are excluded from the calendar.

## Client reminders

The default lead time is 1,440 minutes. Owners and admins can set five minutes to seven days per clinic.

For direct email delivery, select a client contact and the reminder language when booking, with the client's permission. The selector lists only that client's contacts with an address. No contact is selected by default. The worker sends a generic date and time without client, practitioner, or service names. The address is resolved from the contact at claim time. Delivery requires the existing server email configuration and a scheduler posting to `/api/cron/appointment-reminders` with `X-Cron-Secret`. Schedule it more frequently than the clinic's lead time, such as every minute for a five-minute lead time.

Without an email contact, the existing `appointment.reminder` outbox integration remains available. The connected automation resolves the client channel. An email booking is excluded from that outbox path to avoid sending through both paths.

Each email attempt has an exclusive claim and a stable delivery key. A booking cannot move or cancel during its ten-minute delivery lease. The screen shows provider acceptance, failure, or uncertainty. Provider acceptance does not prove receipt. Failed or expired attempts are not automatically resent, because a failed acknowledgement can follow a successful send. Check the provider outcome before contacting a client again. A moved appointment gets a new reminder for its new start time. If email is unconfigured, the worker reports it as disabled and does not claim recipients.

## Practitioner notifications and desktop port

New, moved, and cancelled bookings create generic in-app notices. Mobile push uses the existing enrolled-device worker, notification preferences, and clinic permission checks. Push is opt-in. No client or service detail is placed in its payload. A change of practitioner also notifies the previous practitioner.

The Go platform registry implements the reminder cron operation through organization-scoped database commands and its existing scheduler authority. Email uses the optional `AutomationOptions.ReminderEmail` adapter with the existing sales email interface. An absent adapter reports email as disabled while retaining outbox queuing. This package port does not establish that a particular installed desktop build has wired or exercised that adapter.

## Front desk queue

The hospital front desk (role key `pos_clinic_desk`) sees an administrative queue built from `clinic_appointments`. It shows no patient names, notes or chart fields. Charts moved to `GET /api/v2/commercial/clinic/charts` and need `records:access`.

- `GET /api/v2/commercial/clinic` returns `200 {"items":[…]}`, ordered by `scheduled_at` then `queue_ref`. The list may be empty.
- `GET /api/v2/commercial/clinic/queue/{queue_ref}` returns `200 {"item":{…}}`. An appointment outside the caller's queue returns `404`. A `queue_ref` that is not a UUID returns `400`.
- Each item has exactly four fields: `queue_ref` (the appointment UUID), `scheduled_at` (RFC 3339), `destination` (the service name) and `status` (the appointment status).
- Both routes need `clinic:access`. Desk staff also need an active `pos_clinic_desk` binding in `staff_role_bindings` and exactly one current row in `private.hospital_desk_shifts` for a site in that binding. A missing, expired, overlapping or wrong-site shift returns `403`. No session returns `401`.
- For desk staff the queue holds appointments in the caller's organization whose room has the shift's `site_code` and whose start falls inside the shift. An owner or admin who holds `clinic:access` needs no shift and sees every appointment that starts on the current Asia/Bangkok day in any room with a `site_code`. Owners and admins do not get `clinic:access` from their own role. Rooms without a `site_code` contribute nothing.

Shift rows are trusted scheduling input. They have no API yet and must be written by an administrator in the database. Memory workspaces always return `403`. The database function is `public.hospital_desk_queue` in `db/migrations/20261231004130_hospital_desk_queue.sql`. The native proof is `TestHospitalDeskQueueOnPostgres` with `OBSERP_PG_BIN` and `OBSERP_NATIVE_TEST_BUNDLE` set.

## Verification

Synthetic coverage is in `lib/appointments/*.test.ts`, `db/tests/clinic_appointments.sql`, `db/tests/clinic-appointments-concurrency.test.mjs`, `e2e/appointments.spec.ts`, and the Go platform appointment tests. Real email receipt and mobile push receipt require an owner-operated test installation. Automated transport tests do not establish that those external accounts or physical devices work.

Owner-operated receipt verification is tracked in #613.
