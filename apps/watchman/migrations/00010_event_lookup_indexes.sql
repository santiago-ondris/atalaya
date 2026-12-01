-- +goose Up

-- P1: cinco consultas calientes (lista de eventos y su conteo, detalle,
-- snapshot del reporte diario y desglose de costos) filtran interpretations por
-- error_event_id y toman la más reciente. Sin este índice, cada una era un seq
-- scan de interpretations por cada evento considerado.
CREATE INDEX IF NOT EXISTS interpretations_event_recent_idx
    ON interpretations (error_event_id, created_at DESC);

-- P3: la línea de tiempo de la Bitácora y el snapshot del reporte diario
-- filtran error_events por integración y rango de fechas a la vez.
CREATE INDEX IF NOT EXISTS error_events_integration_occurred_idx
    ON error_events (integration_id, occurred_at DESC);

-- +goose Down

DROP INDEX IF EXISTS error_events_integration_occurred_idx;
DROP INDEX IF EXISTS interpretations_event_recent_idx;
