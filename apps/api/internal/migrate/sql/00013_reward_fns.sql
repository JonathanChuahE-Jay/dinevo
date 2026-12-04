-- +goose Up
-- Platform rewards logic lives in definer functions: tenants may call them for THEIR OWN merchant id only
-- (checked against the RLS context), and never read or write the global points tables directly.

-- +goose StatementBegin
CREATE FUNCTION platform_earn(p_merchant uuid, p_customer uuid, p_order uuid, p_money_cents bigint) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE per_rm numeric; pts bigint; ins int;
BEGIN
  IF app_merchant() IS NOT NULL AND app_merchant() <> p_merchant THEN RAISE EXCEPTION 'merchant mismatch' USING ERRCODE='42501'; END IF;
  IF NOT EXISTS (SELECT 1 FROM orders WHERE id=p_order AND merchant_id=p_merchant AND customer_id=p_customer) THEN RETURN 0; END IF;
  IF NOT coalesce((SELECT platform_rewards AND enabled FROM loyalty_programs WHERE merchant_id=p_merchant), false) THEN RETURN 0; END IF;
  SELECT points_per_rm INTO per_rm FROM platform_settings;
  pts := floor(p_money_cents::numeric / 100 * per_rm);
  IF pts <= 0 THEN RETURN 0; END IF;
  INSERT INTO platform_points_ledger(customer_id, issuer_merchant_id, kind, points, order_id)
    VALUES (p_customer, p_merchant, 'earn', pts, p_order) ON CONFLICT DO NOTHING;
  GET DIAGNOSTICS ins = ROW_COUNT;
  IF ins = 0 THEN RETURN 0; END IF;
  INSERT INTO platform_points(customer_id, issuer_merchant_id, points) VALUES (p_customer, p_merchant, pts)
    ON CONFLICT (customer_id, issuer_merchant_id) DO UPDATE SET points = platform_points.points + pts;
  RETURN pts;
END $$;
-- +goose StatementEnd

-- Returns the money value (sen) granted; 0 if nothing could be redeemed. Idempotent per payment id.
-- +goose StatementBegin
CREATE FUNCTION platform_redeem(p_merchant uuid, p_customer uuid, p_order uuid, p_payment uuid, p_points bigint, p_due_cents bigint) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE pv numeric; prev bigint; max_pts bigint; have bigint; want bigint; left_pts bigint; use_pts bigint; v bigint; total bigint := 0; r record;
BEGIN
  IF app_merchant() IS NOT NULL AND app_merchant() <> p_merchant THEN RAISE EXCEPTION 'merchant mismatch' USING ERRCODE='42501'; END IF;
  IF NOT EXISTS (SELECT 1 FROM orders WHERE id=p_order AND merchant_id=p_merchant AND customer_id=p_customer) THEN RAISE EXCEPTION 'order/customer mismatch' USING ERRCODE='42501'; END IF;
  IF NOT coalesce((SELECT platform_rewards AND enabled FROM loyalty_programs WHERE merchant_id=p_merchant), false) THEN RAISE EXCEPTION 'not_participating' USING ERRCODE='P0001'; END IF;
  SELECT coalesce(sum(value_cents),0) INTO prev FROM platform_points_ledger WHERE payment_id=p_payment AND kind='redeem';
  IF prev > 0 THEN RETURN prev; END IF;
  SELECT point_value_cents INTO pv FROM platform_settings;
  IF pv <= 0 THEN RETURN 0; END IF;
  max_pts := floor(p_due_cents / pv);
  SELECT coalesce(sum(points),0) INTO have FROM platform_points WHERE customer_id=p_customer AND points>0;
  want := p_points;
  IF want <= 0 OR want > max_pts THEN want := max_pts; END IF;
  IF want > have THEN want := have; END IF;
  IF want <= 0 THEN RETURN 0; END IF;
  left_pts := want;
  -- own points first, then other issuers; fixed lock order avoids deadlocks
  FOR r IN SELECT issuer_merchant_id AS issuer, points FROM platform_points WHERE customer_id=p_customer AND points>0
           ORDER BY (issuer_merchant_id = p_merchant) DESC, issuer_merchant_id FOR UPDATE LOOP
    EXIT WHEN left_pts = 0;
    use_pts := LEAST(r.points, left_pts);
    v := floor(use_pts * pv);
    UPDATE platform_points SET points = points - use_pts WHERE customer_id=p_customer AND issuer_merchant_id=r.issuer;
    INSERT INTO platform_points_ledger(customer_id, issuer_merchant_id, redeemer_merchant_id, kind, points, value_cents, order_id, payment_id)
      VALUES (p_customer, r.issuer, p_merchant, 'redeem', -use_pts, v, p_order, p_payment);
    IF r.issuer <> p_merchant AND v > 0 THEN
      INSERT INTO reward_cross(issuer_merchant_id, redeemer_merchant_id, value_cents, payment_id) VALUES (r.issuer, p_merchant, v, p_payment);
    END IF;
    total := total + v;
    left_pts := left_pts - use_pts;
  END LOOP;
  RETURN total;
END $$;
-- +goose StatementEnd

-- Restores points (and reverses cross-merchant liability) when a platform_points tender is refunded.
-- +goose StatementBegin
CREATE FUNCTION platform_restore(p_merchant uuid, p_payment uuid, p_amount_cents bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE total bigint; restored bigint; remaining bigint; back bigint; pts bigint; r record;
BEGIN
  IF app_merchant() IS NOT NULL AND app_merchant() <> p_merchant THEN RAISE EXCEPTION 'merchant mismatch' USING ERRCODE='42501'; END IF;
  SELECT coalesce(sum(value_cents),0) INTO total FROM platform_points_ledger WHERE payment_id=p_payment AND kind='redeem' AND redeemer_merchant_id=p_merchant;
  IF total = 0 THEN RETURN; END IF;
  SELECT coalesce(sum(value_cents),0) INTO restored FROM platform_points_ledger WHERE payment_id=p_payment AND kind='restore';
  remaining := LEAST(p_amount_cents, total - restored);
  IF remaining <= 0 THEN RETURN; END IF;
  FOR r IN SELECT customer_id, issuer_merchant_id AS issuer, points, value_cents FROM platform_points_ledger WHERE payment_id=p_payment AND kind='redeem' AND value_cents > 0 ORDER BY id LOOP
    EXIT WHEN remaining = 0;
    back := LEAST(r.value_cents, remaining);
    pts := (-r.points) * back / r.value_cents;
    IF pts <= 0 THEN CONTINUE; END IF;
    UPDATE platform_points SET points = points + pts WHERE customer_id=r.customer_id AND issuer_merchant_id=r.issuer;
    INSERT INTO platform_points_ledger(customer_id, issuer_merchant_id, redeemer_merchant_id, kind, points, value_cents, payment_id)
      VALUES (r.customer_id, r.issuer, p_merchant, 'restore', pts, back, p_payment);
    IF r.issuer <> p_merchant THEN
      INSERT INTO reward_cross(issuer_merchant_id, redeemer_merchant_id, value_cents, payment_id) VALUES (r.issuer, p_merchant, -back, p_payment);
    END IF;
    remaining := remaining - back;
  END LOOP;
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION platform_earn, platform_redeem, platform_restore FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform_earn, platform_redeem, platform_restore TO restaurant_app, restaurant_platform;

-- +goose Down
DROP FUNCTION platform_restore, platform_redeem, platform_earn;
