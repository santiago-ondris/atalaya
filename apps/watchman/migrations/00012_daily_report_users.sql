-- +goose Up

-- El reporte pasa a medir las últimas 24 h (20:00 a 20:00 ARG), así que
-- period_end coincide con la hora de envío. El límite para reintentar el envío
-- (antes implícito en period_end = medianoche) queda en su propia columna.
ALTER TABLE daily_reports ADD COLUMN deliver_until timestamptz;
UPDATE daily_reports SET deliver_until = period_end;
ALTER TABLE daily_reports ALTER COLUMN deliver_until SET NOT NULL;

-- Usuarios distintos del frontend en producción. NULL cuando la fuente no
-- identifica usuarios (por ejemplo, un frontend que no llama a setUser).
ALTER TABLE daily_report_applications
    ADD COLUMN activity_users bigint,
    ADD CONSTRAINT daily_report_activity_users_nonnegative CHECK (activity_users IS NULL OR activity_users >= 0);

-- +goose Down

ALTER TABLE daily_report_applications
    DROP CONSTRAINT daily_report_activity_users_nonnegative,
    DROP COLUMN activity_users;
ALTER TABLE daily_reports DROP COLUMN deliver_until;
