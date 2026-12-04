-- +goose Up
-- The tenant role may not read global customer tables. These narrow SECURITY DEFINER
-- functions expose only the yes/no answers tenant code needs (consent, reachable
-- channel, birthday audience) without exposing contact details.

-- +goose StatementBegin
CREATE FUNCTION consent_allowed(p_customer uuid, p_merchant uuid, p_channel text, p_purpose text) RETURNS boolean
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE g boolean;
BEGIN
  SELECT granted INTO g FROM consents
   WHERE customer_id = p_customer AND channel = p_channel AND purpose = p_purpose
     AND (merchant_id IS NOT DISTINCT FROM p_merchant OR merchant_id IS NULL)
   ORDER BY (merchant_id IS NOT NULL) DESC, id DESC LIMIT 1;
  IF NOT FOUND THEN RETURN p_purpose = 'service'; END IF;
  RETURN g;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION best_channel(p_customer uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT CASE
    WHEN EXISTS (SELECT 1 FROM push_tokens WHERE customer_id = p_customer) THEN 'push'
    WHEN EXISTS (SELECT 1 FROM customers WHERE id = p_customer AND email IS NOT NULL AND status = 'active') THEN 'email'
    ELSE NULL END
$$;
-- +goose StatementEnd

-- Members of THIS merchant (current RLS scope) whose birthday is today.
-- +goose StatementBegin
CREATE FUNCTION birthday_members(p_merchant uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT a.customer_id FROM loyalty_accounts a JOIN customers c ON c.id = a.customer_id
   WHERE a.merchant_id = p_merchant AND c.status = 'active' AND c.birthday IS NOT NULL
     AND to_char(c.birthday, 'MM-DD') = to_char(now(), 'MM-DD')
$$;
-- +goose StatementEnd

-- A customer exists and is active (for attaching to an order).
-- +goose StatementBegin
CREATE FUNCTION customer_active(p_customer uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT coalesce((SELECT status = 'active' FROM customers WHERE id = p_customer), false)
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION consent_allowed, best_channel, birthday_members, customer_active FROM PUBLIC;
GRANT EXECUTE ON FUNCTION consent_allowed, best_channel, birthday_members, customer_active TO restaurant_app, restaurant_platform;

-- +goose Down
DROP FUNCTION customer_active, birthday_members, best_channel, consent_allowed;
