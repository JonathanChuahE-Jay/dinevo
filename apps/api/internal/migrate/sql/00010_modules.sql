-- +goose Up
-- Entitlement check usable from SQL (public discovery, QR, booking run on the platform role).
-- +goose StatementBegin
CREATE FUNCTION merchant_has_module(p_merchant uuid, p_module text) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM merchants m JOIN plans p ON p.code = m.plan_code
     WHERE m.id = p_merchant AND m.status = 'active'
       AND (p_module = ANY (p.modules)
            OR EXISTS (SELECT 1 FROM merchant_addons ma JOIN addons a ON a.code = ma.addon_code
                        WHERE ma.merchant_id = m.id AND ma.active AND p_module = ANY (a.modules))))
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION merchant_has_module FROM PUBLIC;
GRANT EXECUTE ON FUNCTION merchant_has_module TO restaurant_app, restaurant_platform;

-- Commission writes go through narrow definer functions: the tenant role has no INSERT/UPDATE
-- on commissions, so a merchant can never alter what the platform charges it.
-- +goose StatementBegin
CREATE FUNCTION record_commission(p_merchant uuid, p_order uuid, p_base bigint, p_rate int, p_commission bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF app_merchant() IS NOT NULL AND app_merchant() <> p_merchant THEN
    RAISE EXCEPTION 'merchant mismatch' USING ERRCODE = '42501';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM orders WHERE id = p_order AND merchant_id = p_merchant) THEN
    RAISE EXCEPTION 'order does not belong to merchant' USING ERRCODE = '42501';
  END IF;
  INSERT INTO commissions(merchant_id, order_id, base_cents, rate_bps, commission_cents)
  VALUES (p_merchant, p_order, p_base, p_rate, p_commission) ON CONFLICT (order_id) DO NOTHING;
END $$;
-- +goose StatementEnd

-- Reverses commission in proportion to gateway money refunded; never above what was charged.
-- +goose StatementBegin
CREATE FUNCTION reverse_commission(p_merchant uuid, p_order uuid) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE base bigint; comm bigint; rev bigint; refunded bigint; want bigint;
BEGIN
  IF app_merchant() IS NOT NULL AND app_merchant() <> p_merchant THEN
    RAISE EXCEPTION 'merchant mismatch' USING ERRCODE = '42501';
  END IF;
  SELECT base_cents, commission_cents, reversed_cents INTO base, comm, rev
    FROM commissions WHERE order_id = p_order AND merchant_id = p_merchant FOR UPDATE;
  IF NOT FOUND OR base = 0 THEN RETURN; END IF;
  SELECT coalesce(sum(r.amount_cents), 0) INTO refunded FROM refunds r JOIN payments p ON p.id = r.payment_id
   WHERE r.order_id = p_order AND p.method IN ('card','duitnow_qr','ewallet','fpx');
  want := LEAST(comm, comm * refunded / base);
  IF want > rev THEN
    UPDATE commissions SET reversed_cents = want WHERE order_id = p_order AND merchant_id = p_merchant;
  END IF;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION record_commission, reverse_commission FROM PUBLIC;
GRANT EXECUTE ON FUNCTION record_commission, reverse_commission TO restaurant_app, restaurant_platform;

-- +goose Down
DROP FUNCTION reverse_commission, record_commission;
DROP FUNCTION merchant_has_module;
