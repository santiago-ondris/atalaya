package meta

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Sender interface {
	Send(context.Context, string) (int64, int, error)
}
type Signal struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Detail     string     `json:"detail,omitempty"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
}
type Health struct {
	Status      string           `json:"status"`
	GeneratedAt time.Time        `json:"generated_at"`
	Signals     []Signal         `json:"signals"`
	Queues      map[string]int64 `json:"queues"`
}

func Heartbeat(ctx context.Context, pool *pgxpool.Pool, signal string) {
	write := func() {
		_, _ = pool.Exec(ctx, `INSERT INTO service_heartbeats(signal,last_seen_at)VALUES($1,now()) ON CONFLICT(signal)DO UPDATE SET last_seen_at=excluded.last_seen_at`, signal)
	}
	write()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			write()
		}
	}
}

type Monitor struct {
	Pool         *pgxpool.Pool
	Sender       Sender
	PingURL      string
	PollInterval time.Duration
	Client       *http.Client
	Now          func() time.Time
}

func New(pool *pgxpool.Pool, sender Sender, pingURL string, pollInterval time.Duration) *Monitor {
	return &Monitor{Pool: pool, Sender: sender, PingURL: pingURL, PollInterval: pollInterval, Client: &http.Client{Timeout: 5 * time.Second}, Now: time.Now}
}
func (m *Monitor) Run(ctx context.Context) {
	m.cycle(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.cycle(ctx)
		}
	}
}
func (m *Monitor) cycle(ctx context.Context) {
	health, err := m.Health(ctx)
	if err != nil {
		return
	}
	for _, s := range health.Signals {
		m.transition(ctx, s)
	}
	if m.PingURL != "" && m.Pool.Ping(ctx) == nil {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.PingURL, nil)
		if response, e := m.Client.Do(req); e == nil {
			response.Body.Close()
		}
	}
}

// alertDwell es cuánto tiene que sostenerse un estado antes de avisarlo. Evita
// que una señal que oscila (un pico breve de cola, un deploy) mande un par
// "degradado"/"recuperado" en cada vuelta del monitor.
const alertDwell = 3 * time.Minute

func (m *Monitor) transition(ctx context.Context, s Signal) {
	unhealthy := s.Status != "healthy"
	var changedAt time.Time
	var alerted *bool
	err := m.Pool.QueryRow(ctx, `INSERT INTO health_signal_states(signal,unhealthy,detail,changed_at)VALUES($1,$2,$3,now()) ON CONFLICT(signal)DO UPDATE SET unhealthy=excluded.unhealthy,detail=excluded.detail,changed_at=CASE WHEN health_signal_states.unhealthy<>excluded.unhealthy THEN now() ELSE health_signal_states.changed_at END RETURNING changed_at,alerted_unhealthy`, s.Name, unhealthy, s.Detail).Scan(&changedAt, &alerted)
	if err != nil || m.Sender == nil || !shouldAlert(unhealthy, changedAt, alerted, m.Now(), alertDwell) {
		return
	}
	if _, _, err := m.Sender.Send(ctx, fmt.Sprintf("Atalaya · salud interna\n%s: %s\n%s", s.Name, stateLabel(s.Status), s.Detail)); err != nil {
		return // se reintenta en el próximo ciclo
	}
	_, _ = m.Pool.Exec(ctx, `UPDATE health_signal_states SET alerted_unhealthy=$2,alerted_at=now() WHERE signal=$1`, s.Name, unhealthy)
}

// shouldAlert decide si corresponde avisar: el estado actual difiere del último
// avisado y se sostuvo al menos dwell. Una señal nunca avisada se asume sana,
// así que la primera vez que aparece sana no manda un "recuperado".
func shouldAlert(unhealthy bool, changedAt time.Time, alerted *bool, now time.Time, dwell time.Duration) bool {
	lastAlerted := alerted != nil && *alerted
	if unhealthy == lastAlerted {
		return false
	}
	return now.Sub(changedAt) >= dwell
}

func stateLabel(status string) string {
	switch status {
	case "healthy":
		return "recuperado"
	case "unknown":
		return "sin evaluar"
	default:
		return "degradado"
	}
}

func (m *Monitor) Health(ctx context.Context) (Health, error) {
	now := m.Now().UTC()
	h := Health{Status: "healthy", GeneratedAt: now, Queues: map[string]int64{}, Signals: []Signal{}}
	rows, err := m.Pool.Query(ctx, `SELECT signal,last_seen_at FROM service_heartbeats ORDER BY signal`)
	if err != nil {
		return h, err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		var at time.Time
		if err = rows.Scan(&name, &at); err != nil {
			rows.Close()
			return h, err
		}
		seen[name] = true
		status := "healthy"
		detail := ""
		if now.Sub(at) > 90*time.Second {
			status = "degraded"
			detail = "heartbeat vencido"
		}
		h.Signals = append(h.Signals, Signal{Name: name, Status: status, Detail: detail, LastSeenAt: &at})
	}
	rows.Close()
	for _, name := range []string{"interpreter_worker", "notification_worker", "report_worker", "health_checker", "internal_evaluator"} {
		if !seen[name] {
			h.Signals = append(h.Signals, Signal{Name: name, Status: "unknown", Detail: "sin heartbeat"})
		}
	}
	var stale int64
	staleErr := m.Pool.QueryRow(ctx, stalePollersQuery, now.Add(-3*m.PollInterval)).Scan(&stale)
	h.Queues["stale_pollers"] = stale
	for _, q := range []struct{ name, table string }{{"interpreter_pending", "interpretation_jobs"}, {"telegram_pending", "notification_jobs"}} {
		var count int64
		// Solo cuenta lo que ya está listo para procesarse: los reintentos con
		// backoff y los resúmenes agrupados programados a futuro no son backlog.
		query := fmt.Sprintf("SELECT count(*) FROM %s WHERE status IN ('pending','processing') AND available_at <= now()", q.table)
		if e := m.Pool.QueryRow(ctx, query).Scan(&count); e == nil {
			h.Queues[q.name] = count
		}
	}
	// El atraso se mide desde available_at (cuándo el job quedó listo), no desde
	// created_at: un group_summary se crea al abrir la ventana de alerta pero se
	// programa para cuando cierra, y un reintento espera su backoff a propósito.
	// Telegram tolera 15 min porque el rate limit por app puede retener jobs
	// hasta 10 min (ventana por defecto).
	var oldInterpreter, failedInterpreter, oldTelegram int64
	interpreterErr := errors.Join(
		m.Pool.QueryRow(ctx, `SELECT count(*) FROM interpretation_jobs WHERE status='pending' AND available_at<$1`, now.Add(-5*time.Minute)).Scan(&oldInterpreter),
		m.Pool.QueryRow(ctx, `SELECT count(*) FROM interpretation_jobs WHERE status='failed' AND updated_at>$1`, now.Add(-15*time.Minute)).Scan(&failedInterpreter),
	)
	telegramErr := m.Pool.QueryRow(ctx, `SELECT count(*) FROM notification_jobs WHERE status IN('pending','processing') AND available_at<$1`, now.Add(-15*time.Minute)).Scan(&oldTelegram)
	h.Signals = append(h.Signals,
		evaluated("pollers", staleErr, stale > 0, detail(stale, "detenidos")),
		evaluated("interpreter_queue", interpreterErr, oldInterpreter > 0 || failedInterpreter >= 3 || h.Queues["interpreter_pending"] >= 20, fmt.Sprintf("pendientes=%d atrasados=%d fallos_15m=%d", h.Queues["interpreter_pending"], oldInterpreter, failedInterpreter)),
		evaluated("telegram_queue", telegramErr, oldTelegram > 0 || h.Queues["telegram_pending"] >= 20, fmt.Sprintf("pendientes=%d atrasados=%d", h.Queues["telegram_pending"], oldTelegram)),
	)
	for _, s := range h.Signals {
		if s.Status != "healthy" {
			h.Status = "degraded"
			break
		}
	}
	return h, nil
}

// stalePollersQuery cuenta integraciones habilitadas cuyo último intento de
// polling (registrado en source_checkpoints) es más viejo que el umbral. Una
// integración que nunca se intentó se mide desde su creación, para no marcar
// como detenida una recién dada de alta antes de su primer ciclo.
const stalePollersQuery = `SELECT count(*) FROM integrations i LEFT JOIN source_checkpoints c ON c.integration_id = i.id WHERE i.enabled AND COALESCE(c.last_attempt_at, i.created_at) < $1`

// evaluated arma una señal a partir de una condición de degradación. Si la
// consulta que la alimenta falló, la señal queda en "unknown" con el error como
// detalle: un fallo de evaluación nunca debe reportarse como "healthy".
func evaluated(name string, err error, degraded bool, okDetail string) Signal {
	if err != nil {
		return Signal{Name: name, Status: "unknown", Detail: "no se pudo evaluar: " + err.Error()}
	}
	return Signal{Name: name, Status: state(degraded), Detail: okDetail}
}

func state(b bool) string {
	if b {
		return "degraded"
	}
	return "healthy"
}
func detail(n int64, label string) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d %s", n, strings.TrimSpace(label))
}
