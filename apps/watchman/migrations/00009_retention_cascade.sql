-- +goose Up

-- La purga de retención borra filas de error_events. Sin cascada, cualquier
-- evento con interpretación bloqueaba el DELETE (error 23503) y la purga nunca
-- borraba nada. La cadena completa es:
--   error_events -> interpretation_jobs (ya cascadeaba)
--   error_events / interpretation_jobs -> interpretations
--   interpretations -> alert_windows -> notification_jobs (ya cascadeaba)

ALTER TABLE interpretations
    DROP CONSTRAINT interpretations_error_event_id_fkey,
    ADD CONSTRAINT interpretations_error_event_id_fkey
        FOREIGN KEY (error_event_id) REFERENCES error_events(id) ON DELETE CASCADE,
    DROP CONSTRAINT interpretations_job_id_fkey,
    ADD CONSTRAINT interpretations_job_id_fkey
        FOREIGN KEY (job_id) REFERENCES interpretation_jobs(id) ON DELETE CASCADE;

ALTER TABLE alert_windows
    DROP CONSTRAINT alert_windows_first_interpretation_id_fkey,
    ADD CONSTRAINT alert_windows_first_interpretation_id_fkey
        FOREIGN KEY (first_interpretation_id) REFERENCES interpretations(id) ON DELETE CASCADE;

-- +goose Down

ALTER TABLE alert_windows
    DROP CONSTRAINT alert_windows_first_interpretation_id_fkey,
    ADD CONSTRAINT alert_windows_first_interpretation_id_fkey
        FOREIGN KEY (first_interpretation_id) REFERENCES interpretations(id);

ALTER TABLE interpretations
    DROP CONSTRAINT interpretations_job_id_fkey,
    ADD CONSTRAINT interpretations_job_id_fkey
        FOREIGN KEY (job_id) REFERENCES interpretation_jobs(id),
    DROP CONSTRAINT interpretations_error_event_id_fkey,
    ADD CONSTRAINT interpretations_error_event_id_fkey
        FOREIGN KEY (error_event_id) REFERENCES error_events(id);
