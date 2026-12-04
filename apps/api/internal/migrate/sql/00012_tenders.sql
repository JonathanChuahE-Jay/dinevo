-- +goose Up
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check CHECK (method IN
  ('cash','card','duitnow_qr','ewallet','fpx','other','points','voucher','gift_card','platform_points','subscription'));
-- +goose Down
ALTER TABLE payments DROP CONSTRAINT payments_method_check;
ALTER TABLE payments ADD CONSTRAINT payments_method_check CHECK (method IN
  ('cash','card','duitnow_qr','ewallet','fpx','other','points','voucher','gift_card'));
