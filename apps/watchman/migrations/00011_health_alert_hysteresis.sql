-- +goose Up

-- Último estado efectivamente avisado por Telegram para cada señal de salud
-- interna. Con esto el monitor avisa solo cuando un estado nuevo se sostiene,
-- en lugar de en cada transición. Las filas existentes se marcan como ya
-- avisadas en su estado actual (el comportamiento anterior avisaba en cada
-- transición), para que el deploy no repita avisos.
ALTER TABLE health_signal_states ADD COLUMN alerted_unhealthy boolean;
UPDATE health_signal_states SET alerted_unhealthy = unhealthy, alerted_at = COALESCE(alerted_at, changed_at);

-- +goose Down

ALTER TABLE health_signal_states DROP COLUMN alerted_unhealthy;
