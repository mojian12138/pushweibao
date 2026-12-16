-- The project record also keeps the customer's phone number and the partner
-- (agent / integrator) details, so a reminder or the device page can name
-- everyone involved without leaving the record.
ALTER TABLE projects ADD COLUMN customer_phone TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN partner_type TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN partner_company TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN partner_contact TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN partner_phone TEXT NOT NULL DEFAULT '';
