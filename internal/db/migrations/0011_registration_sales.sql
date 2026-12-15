-- Organization admins choose whether people may sign up by themselves
-- (closed until they open it). Those who do start as listeners only.
ALTER TABLE organizations ADD COLUMN open_registration boolean NOT NULL DEFAULT false;

-- A track is on sale only once buyers can play it: its key must be shared
-- with the key service, so a successful payment alone completes a purchase.
-- Tracks put on sale without it go off sale until the artist saves them again.
UPDATE listings SET on_sale = false WHERE on_sale AND service_key IS NULL;
ALTER TABLE listings ADD CONSTRAINT listings_on_sale_needs_key CHECK (NOT on_sale OR service_key IS NOT NULL);
