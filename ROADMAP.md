# Atalaya — Roadmap de auditoría

> Auditoría de solo lectura sobre el commit `42e86c8` (rama `main`, árbol limpio: no había cambios sin commitear al momento de auditar).
> Alcance: `apps/watchman` (Go, 41 archivos / ~6.200 líneas), `apps/interpreter` (Python FastAPI, ~550 líneas), `apps/command-center` (React + TS, ~4.300 líneas), migraciones SQL, `compose.yaml`, workflow de CI y la Pages Function de Cloudflare.
> Cada hallazgo fue verificado leyendo el código y el esquema reales. Lo que no se pudo verificar está marcado explícitamente como **NO VERIFICADO**.

## Estado

| Punto | Estado | Fecha |
|---|---|---|
| §4.B2 Watchdog de pollers | ✅ Hecho | 2026-11-30 |
| §4.B3 Alerta de presupuesto en segundo plano | ✅ Hecho | 2026-11-30 |
| §4.B5 Efecto secundario del GET de costos | ✅ Hecho (con B3) | 2026-11-30 |
| §4.B4 Presupuesto hardcodeado en ruta de respaldo | ✅ Hecho (con B3) | 2026-11-30 |
| §4.B1 Purga de retención | ✅ Arreglada. Decisión: no se conservan eventos viejos (se descarta §3.6). Se activa seteando `EVENT_RETENTION_DAYS` en Railway | 2026-11-30 |
| §1.1 Exposición del Interpreter | 🟢 Verificado: sin dominio público, solo red privada de Railway. Riesgo inmediato bajo; el token entre servicios queda como defensa en profundidad | 2026-11-30 |
| §2.P1 Índice `interpretations(error_event_id)` | ✅ Hecho | 2026-11-30 |
| §2.P3 Índice `error_events(integration_id, occurred_at)` | ✅ Hecho | 2026-11-30 |
| Ruido de la salud interna (auditoría 2026-09, ver §4.C1) | ✅ Hecho | 2026-11-30 |
| Reporte diario con usuarios reales (§4.C2) | ✅ Hecho; Wheels House necesita `Sentry.setUser` en su frontend | 2026-11-30 |
| §2.F1 Respuestas tardías de un filtro anterior | ✅ Hecho | 2026-11-30 |
| §1.2 Login: caída por memoria con Argon2 | ✅ Hecho (tope de verificaciones simultáneas) | 2026-11-30 |
| §3.6 Retención en dos niveles | ⛔ Descartado: no interesa conservar eventos viejos | 2026-11-30 |
| §4.C3 Cursor del poller de Sentry | ⛔ Descartado por decisión del usuario | 2026-11-30 |
| Resto (§1.1 token, P2, P4–P11, F2–F6, §3, §4.A, B6, B7) | Opcional, sin urgencia | — |

---

## Resumen

Atalaya está bien construida para su tamaño: **todo el SQL es parametrizado** (no hay inyección en ningún punto), los mensajes de Telegram escapan HTML correctamente, las sesiones se guardan hasheadas con SHA-256, la contraseña usa Argon2id con comparación en tiempo constante y los webhooks de deploy validan su token con `subtle.ConstantTimeCompare`. El problema no es la calidad del código línea a línea, sino **dos agujeros de autenticación en los bordes** y **tres features documentadas que están silenciosamente rotas**.

Lo más importante, en el orden en que conviene atacarlo:

1. **El Interpreter no tiene ninguna autenticación** (§1.1). Es un proxy abierto hacia OpenRouter con la API key del proyecto. Es el único hallazgo con impacto económico directo.
2. **El login no tiene rate limiting ni lockout** (§1.2). Fuerza bruta ilimitada contra la única credencial del sistema y, además, DoS trivial: cada intento reserva 64 MiB para Argon2.
3. ~~**Tres bugs de correctitud que anulan features enteras** (§4.B)~~ — **resuelto el 2026-11-30**, ver §4.B1–B3. Texto original: la purga de retención nunca borra nada, el watchdog de pollers detenidos nunca dispara y la alerta de presupuesto LLM solo corre si una persona abre el Centro de Costos. Son baratos de arreglar y hoy dan una falsa sensación de cobertura.
4. **Dos índices faltantes** (§2.P1 y §2.P3) que son una migración de cuatro líneas y hoy convierten la pantalla de Eventos y la de Costos en consultas O(N×M) sobre todo el historial.
5. El resto de rendimiento y el endurecimiento de cabeceras/CSRF (§4.A) pueden esperar a después de los puntos 1–4.


---

## 1. Fixes de seguridad de severidad alta

### 1.1 El servicio Interpreter no tiene autenticación: proxy LLM abierto con la API key de OpenRouter

**Severidad: alta** (crítica si el servicio tiene dominio público en Railway).

**Dónde:**
- `apps/interpreter/src/atalaya_interpreter/api.py:61-81` — `POST /v1/interpretations` no verifica nada: ni token, ni allowlist de IPs, ni firma. Lo único que valida es que `prompt_version` coincida y que la key de OpenRouter esté configurada.
- `apps/interpreter/src/atalaya_interpreter/openrouter.py:111-117` — ese handler llama a OpenRouter con `Authorization: Bearer {openrouter_api_key}`.
- `apps/watchman/internal/interpreter/client.go:50-55` — el Watchman, que es el único cliente legítimo, **tampoco envía ninguna credencial** (solo `Content-Type` y `X-Correlation-ID`). Es decir: no existe secreto compartido entre servicios que se pueda empezar a exigir sin tocar ambos lados.
- `compose.yaml:109-110` — en local el Interpreter publica el puerto 8000 al host.

**Qué es explotable y cómo:**

Cualquiera que alcance el host del Interpreter puede hacer:

```
POST /v1/interpretations
{"prompt_version":"error-analysis-v1","event":{...payload válido...}}
```

y obtener una completion paga. El payload es trivial de construir: el contrato está en `models.py:12-30` y el único campo con valores cerrados es `application` (cuatro slugs) y `source` (dos valores). Los campos `message` (hasta 10.000 caracteres) y `stack_trace` (hasta 50.000) son texto libre controlado por el atacante y se insertan directamente en el prompt de usuario (`prompt.py:34-47`), con lo cual el endpoint sirve como LLM de propósito general y no solo como analizador de errores.

Consecuencias concretas:
- **Gasto directo** de la cuenta de OpenRouter. Cada request autoriza hasta 900 tokens de salida (`config.py:18`) y no hay límite de requests por minuto en ningún punto del servicio.
- El presupuesto mensual por defecto es de **5 USD** (`config.go:214`), así que se agota rápido.
- La alerta de presupuesto **no avisaría**, porque solo se evalúa cuando alguien abre el Centro de Costos (ver §4.B3). El agotamiento se descubriría recién cuando los eventos reales dejen de interpretarse.

**Verificado el 2026-11-30:** el Interpreter **no tiene dominio público** en Railway, solo el host privado. El abuso descrito arriba no es posible hoy desde afuera; los puntos 2–4 del fix siguen valiendo como defensa en profundidad. Texto original: ~~**NO VERIFICADO:** si el servicio del Interpreter tiene hoy un dominio público generado en Railway, o si está únicamente en la red privada del proyecto. El runbook (`docs/runbooks/operational-runbook.md:10`) solo dice que está "deployed en Railway" y no documenta la topología de red. **Esto hay que confirmarlo en el panel de Railway antes que nada.**~~ El fix aplica igual en ambos casos: hoy no hay defensa en profundidad, y cualquier error de configuración futuro (generar un dominio, mover el servicio, exponerlo para debuggear) convierte el problema en explotable sin que nada en el código avise.

**Fix recomendado:**

1. **Inmediato (minutos):** confirmar en Railway que el Interpreter no tiene dominio público. Si lo tiene, eliminarlo y apuntar `INTERPRETER_URL` al host interno (`http://<servicio>.railway.internal:8000`).
2. **Autenticación servicio-a-servicio:** agregar un `ATALAYA_INTERPRETER_TOKEN` compartido. En el Interpreter, una dependencia de FastAPI que compare el header entrante con `hmac.compare_digest` y devuelva 401 si falta o no coincide — aplicada a `/v1/interpretations`, dejando `/health` y `/ready` abiertos para los healthchecks de `compose.yaml:111-119`. En el Watchman, mandar ese header en `interpreter/client.go:54`. Si el token no está configurado, el servicio debe **negarse a arrancar**, no abrirse (mismo criterio que ya usa `config.go:223-225` para la contraseña del admin).
3. **Techo de gasto independiente del código:** fijar un límite de gasto en el panel de OpenRouter y usar una key dedicada para este proyecto. Es la única mitigación que no depende de que Atalaya se comporte bien.
4. Opcional pero barato: rate limit por token en el Interpreter (p. ej. 60 req/min), para que un bug del Watchman tampoco pueda vaciar el presupuesto.

---

### 1.2 El login no tiene rate limiting ni bloqueo: fuerza bruta y DoS por consumo de memoria

> ✅ **Punto 2 del fix, hecho (2026-11-30):** `auth.Service` permite como mucho 2 verificaciones Argon2id a la vez (≈128 MiB en el peor caso). Un login que no consigue lugar en 1 s recibe 503 con `Retry-After`, sin calcular el KDF; el Command Center muestra "Probá de nuevo en unos segundos" en lugar de "contraseña incorrecta". Verificado con tests (incluido `-race`): 10 logins simultáneos nunca superan 2 verificaciones en paralelo. Los puntos 1, 3 y 4 (límite por IP, retardo constante, alerta de intentos fallidos) quedan como opcionales: con una herramienta de uso personal y una contraseña fuerte, la fuerza bruta es un riesgo teórico; la caída por memoria era el riesgo real.

**Severidad: alta.**

**Dónde:**
- `apps/watchman/internal/httpserver/server.go:161-184` — handler `login`, registrado en `server.go:74` como `POST /api/v1/session`, **sin ningún middleware de límite**.
- `apps/watchman/internal/httpserver/server.go:173` — el único freno es `time.Sleep(250 * time.Millisecond)` después de un intento fallido.
- `apps/watchman/internal/auth/service.go:35-39` — `Login` ejecuta `VerifyPassword` (Argon2id) antes de cualquier otra consideración.
- `apps/watchman/go.mod` — verificado: **no hay ninguna dependencia de rate limiting** (`golang.org/x/time/rate` ni equivalente) en todo el módulo. El grep de `limiter|ratelimit|throttle` sobre `internal/httpserver/` no devuelve nada.

**Qué es explotable y cómo:**

Hay dos vectores sobre el mismo endpoint.

**(a) Fuerza bruta.** El sistema tiene **una sola credencial compartida** (`auth.Service` guarda un único `passwordHash`, `service.go:25-33`), sin usuario, sin segundo factor y con sesión de 24 horas (`config.go:206`). El `Sleep` de 250 ms es secuencial por request, no global: un atacante que lance 50 requests en paralelo hace ~200 intentos/segundo, porque Go atiende cada uno en su propia goroutine y los sleeps no se suman. Nada registra los intentos fallidos en la base, nada bloquea la IP y nada alerta por Telegram. Una contraseña de calidad media cae en horas. El premio es acceso total: todos los eventos con stack traces completos, metadata de las cuatro aplicaciones de producción, incidentes y publicación en la status page pública.

**(b) Negación de servicio por memoria.** Más grave en lo inmediato. `VerifyPassword` (`auth/service.go:71-92`) lee los parámetros del hash almacenado y corre `argon2.IDKey` con ellos. El hash de ejemplo del proyecto usa `m=65536,t=3,p=2` (`compose.yaml:41`), es decir **64 MiB de RAM por verificación**. Como la verificación ocurre antes de cualquier control y sin semáforo, 30 requests concurrentes a `/api/v1/session` reservan ~2 GiB simultáneos. En un contenedor de Railway con límite de memoria, eso es un OOM kill del Watchman — que es el servicio que hace polling, alerta y sirve la API. Un atacante no autenticado apaga el centro de monitoreo con un bucle de `curl`. No hace falta acertar la contraseña.

**Fix recomendado:**

1. **Limitador por IP delante del handler**, antes de llamar a `s.auth.Login`: p. ej. 5 intentos por IP cada 15 minutos con backoff, usando la IP real (`X-Forwarded-For` del proxy de Railway / Cloudflare, no `RemoteAddr`, que ve el proxy). Responder 429.
2. **Semáforo global de verificaciones Argon2 en vuelo** (un `chan struct{}` con capacidad 2–4). Si está lleno, devolver 503 sin ejecutar el KDF. Esto corta el vector (b) incluso si el limitador por IP se evade con IPs rotativas, y es el arreglo más importante de los dos.
3. Mover el `Sleep` a un retardo constante aplicado a **todas** las respuestas del endpoint (éxito y fallo), o quitarlo: hoy solo retrasa los fallos, lo que de paso confirma al atacante que el request llegó a evaluarse.
4. Registrar intentos fallidos (IP, timestamp) y emitir una alerta por Telegram ante N fallos en una ventana, reusando la cola de notificaciones que ya existe. Es un producto de observabilidad: debería observar sus propios intentos de acceso.
5. Más adelante, no en este fix: usuarios reales y TOTP (ver §3.1).

---

## 2. Mejoras de rendimiento

Ordenadas por relación impacto/esfuerzo: las primeras son las que más rinden por hora invertida.

### Backend

#### P1. Falta el índice `interpretations(error_event_id)` — impacto ALTO, esfuerzo TRIVIAL

> ✅ **Hecho (2026-11-30)** en `migrations/00010_event_lookup_indexes.sql`. Medido contra Postgres real con 20.000 eventos interpretados: el `COUNT` de `ListEventPage` con filtro de severidad bajó de **5.617 ms a 123 ms**, y el plan pasó de un seq scan de `interpretations` por evento a un index scan.

**Dónde:** ninguna migración lo crea. Verificado: los únicos índices sobre `interpretations` son la PK, el `UNIQUE (job_id)` de `migrations/00001:117` y los dos de `migrations/00008:5-6` (`created_at`, `model`).

**Por qué es un problema:** cinco consultas calientes filtran esa tabla por `error_event_id`, y todas hacen hoy un **seq scan completo de `interpretations`**:

- `store/postgres.go:727` — el `LEFT JOIN LATERAL` de `ListEventPage`, que se evalúa **una vez por cada fila de evento considerada**. Es la pantalla de Eventos y también el overview (`httpserver/server.go:223`). El costo es O(eventos × interpretaciones): con 90 días de retención y una interpretación por evento, crece de forma cuadrática.
- `store/postgres.go:753` — el `COUNT(*)` de la misma función, que corre el mismo LATERAL **sin LIMIT** (ver P2).
- `store/postgres.go:791` — el detalle de un evento.
- `store/postgres.go:67` — el LATERAL del snapshot del reporte diario.
- `store/postgres.go:885` — el desglose de costos por aplicación.

**Fix propuesto:** una migración nueva:

```sql
CREATE INDEX IF NOT EXISTS interpretations_event_recent_idx
    ON interpretations (error_event_id, created_at DESC);
```

El índice compuesto con `created_at DESC` sirve además al `ORDER BY ... LIMIT 1` de los LATERAL sin ordenamiento extra.

**Impacto/esfuerzo:** es, por lejos, la mejor relación de toda la lista. Una línea de SQL que cambia el plan de las dos pantallas más usadas de seq scan a index scan.

#### P2. El `COUNT(*)` de `ListEventPage` recorre todo el historial en cada página — impacto ALTO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/postgres.go:747-755`.

**Por qué es un problema:** después de traer 20 filas con `LIMIT/OFFSET`, la función ejecuta un segundo query que reusa exactamente el mismo bloque de joins — incluido el `LEFT JOIN LATERAL` sobre `interpretations` — pero **sin `LIMIT`**. Es decir, para mostrar 20 eventos se evalúa la subconsulta lateral sobre *todas* las filas de `error_events` que pasan el filtro. Esto corre en cada cambio de página y cada cambio de filtro de la pantalla de Eventos (`EventsPage.tsx:27-41`) y en cada carga del overview. Incluso con el índice de P1 aplicado, sigue siendo un recorrido del historial completo.

**Fix propuesto:** dos opciones, de menor a mayor esfuerzo:
- **(a)** Cuando los filtros `severity` y `state` están vacíos —el caso por defecto— el LATERAL no influye en el conteo. Construir en ese caso un `COUNT(*)` sin el LATERAL (solo `error_events` + joins a `integrations`/`applications`), que se resuelve con el índice de `occurred_at`.
- **(b)** Mejor a largo plazo: pasar a paginación por keyset (`WHERE occurred_at < $cursor ORDER BY occurred_at DESC LIMIT n`) y reemplazar el total exacto por un conteo acotado (`LIMIT 1000` + "más de 1000") o un valor cacheado por unos minutos. El `OFFSET` creciente de `EventsPage.tsx:73-74` tiene además el problema clásico de degradarse en páginas profundas.

#### P3. Falta el índice `error_events(integration_id, occurred_at)` — impacto ALTO, esfuerzo TRIVIAL

> ✅ **Hecho (2026-11-30)** en la misma migración que P1. Con 20.000 eventos la mejora es chica (0,57 ms → 0,31 ms para una integración en 7 días), porque el índice por fecha ya acotaba bastante; gana peso a medida que crece el historial.

**Dónde:** `migrations/00001:83-87` crea `(error_group_id, occurred_at DESC)` y `(occurred_at DESC)`, pero no la combinación por integración. Existe el `UNIQUE (integration_id, source_event_id)` de `00001:79-80`, que sirve para la igualdad por integración pero no ordena ni filtra por fecha.

**Por qué es un problema:** tres consultas filtran por integración **y** rango de fechas a la vez:
- `store/operations.go:410` — la línea de tiempo de la Bitácora, que además se une contra un `generate_series` (ver P7). Con período de 7 días y buckets horarios son 168 franjas, cada una con su predicado de rango sobre `error_events`.
- `store/postgres.go:66` — el snapshot del reporte diario, que corre todas las noches a las 20:00.
- `store/postgres.go:130` del monitor (`meta/monitor.go`) y la purga de retención también barren por fecha.

**Fix propuesto:**

```sql
CREATE INDEX IF NOT EXISTS error_events_integration_occurred_idx
    ON error_events (integration_id, occurred_at DESC);
```

Conviene meterla en la misma migración que P1.

#### P4. `GetCostSummary` agrega todo el historial en cada request, con un join de cuatro tablas sin filtro de fecha — impacto ALTO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/postgres.go:842-930`, invocada desde `httpserver/server.go:136` (vía `BudgetMonitor.CheckBudget`) y `:145`.

**Por qué es un problema:** cada visita al Centro de Costos (`features/system/CostCenter.tsx`) dispara cuatro consultas de agregación, y la tercera (`postgres.go:876-888`) es la peor:

```
applications LEFT JOIN integrations LEFT JOIN error_events LEFT JOIN interpretations
GROUP BY a.slug
```

Sin ninguna condición temporal: materializa el producto de *todos* los eventos con *todas* sus interpretaciones, para las cuatro aplicaciones, en cada pulsación de F5. Sin el índice de P1, el join final es además un seq scan por fila. Las otras tres consultas (`:847`, `:862`, `:904`) son `SUM`/`AVG` sobre la tabla completa de `interpretations`.

**Fix propuesto:**
1. Agregar por `interpretations` directamente y resolver la aplicación con un solo join indexado, en lugar de encadenar cuatro `LEFT JOIN` desde `applications`. Lo más simple: denormalizar `application_id` en `interpretations` al insertar (`postgres.go:471-475`), que convierte el desglose por app en un `GROUP BY` de una sola tabla.
2. Cachear el resumen en memoria con TTL de 1–5 minutos. Son datos de costo acumulado: no necesitan ser exactos al segundo.
3. Alternativa más robusta: una tabla de rollup diario (`llm_costs_daily`) que el worker actualice al completar cada interpretación, y que las consultas de la UI lean. Conecta con §3.6.

#### P5. N+1 en `ListDailyReports` — impacto MEDIO, esfuerzo TRIVIAL

**Dónde:** `apps/watchman/internal/store/postgres.go:218-239`, que llama a `loadDailyReportApplications` (`:149`) **dentro del bucle `rows.Next()`**.

**Por qué es un problema:** el frontend pide 30 reportes (`api.ts:221`), así que son 31 consultas por carga de la pantalla de Reportes. Peor: las consultas anidadas se emiten mientras el cursor exterior todavía está abierto, así que cada iteración toma una segunda conexión del pool — un patrón que bajo concurrencia puede agotar `pgxpool`.

**Fix propuesto:** una sola consulta con `WHERE r.report_id = ANY($1)` para todos los IDs y agrupar en Go; o un `json_agg` de las aplicaciones en la consulta principal. Es un cambio de ~20 líneas en una función aislada.

#### P6. `SessionValid` hace un `UPDATE` en cada request autenticado — impacto MEDIO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/postgres.go:25-33`.

**Por qué es un problema:** cada request que pasa por el middleware `private` (`httpserver/server.go:197-215`) ejecuta un `SELECT EXISTS` **y después un `UPDATE` de `last_seen_at`**. Una escritura por lectura de API: dos round-trips, una fila nueva por cada request en el WAL de Postgres y bloat de la tabla. Dado que la UI dispara varios endpoints por pantalla y la StatusPage refresca cada 60 segundos (`StatusPage.tsx:29`), el volumen es constante.

**Fix propuesto:** actualizar `last_seen_at` solo si pasó más de un umbral (`AND last_seen_at < $2 - interval '5 minutes'`), que lo vuelve casi siempre un no-op, o combinar ambas sentencias en un único `UPDATE ... RETURNING true`. El valor de `last_seen_at` no se usa en ninguna decisión funcional: no se pierde nada con granularidad de minutos.

#### P7. La línea de tiempo usa `generate_series` cruzado con `LEFT JOIN` — impacto MEDIO, esfuerzo MEDIO

**Dónde:** `apps/watchman/internal/store/operations.go:408-429`.

**Por qué es un problema:** la consulta cruza las franjas de `generate_series` contra `integrations` y `error_events` y recién después agrupa. El planner tiene que generar el producto franjas × integraciones × eventos candidatos antes del `GROUP BY`; con 168 franjas (7 días por hora) eso multiplica el trabajo en lugar de recorrer los eventos una sola vez. Además, `OperationsTimeline` hace después dos consultas más (`:423` y `:427`), y la de incidentes trae hasta 100 filas aunque la UI solo renderice las que caen en el rango.

**Fix propuesto:** agrupar sobre un único recorrido —`GROUP BY date_trunc('hour', occurred_at)` o `width_bucket`— filtrando por el rango y la integración (apoyado en el índice de P3), y rellenar las franjas vacías con un `LEFT JOIN` de `generate_series` *sobre el resultado ya agregado*, o directamente en Go. Es una reescritura de una consulta, con test de regresión sobre los buckets.

#### P8. `ImportBatch` hace cuatro consultas por evento, serialmente, en una sola transacción — impacto MEDIO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/postgres.go:358-415`.

**Por qué es un problema:** por cada evento del lote se emiten un `SELECT EXISTS` (`:370`), el upsert del grupo (`:377`), el insert del evento (`:394`) y el insert del job (`:401`). Todo secuencial y dentro de una transacción que mantiene tomado el lock del checkpoint (`:364`). Con lotes grandes de Sentry tras un pico de errores, la transacción se alarga y el poller bloquea su propio avance.

**Fix propuesto:**
- El `SELECT EXISTS` de `:370` es **redundante**: ya existe `UNIQUE (integration_id, source_event_id)` (`migrations/00001:79-80`). Reemplazarlo por `ON CONFLICT DO NOTHING` en el insert de `:394` y detectar la fila ya existente por `RETURNING`: ahorra un 25% de los round-trips sin cambiar la semántica de idempotencia.
- Agrupar los upserts de grupos y los inserts de eventos en sentencias multi-fila (`unnest` de arrays), reduciendo de 4N a ~3 consultas por lote.

#### P9. Los workers procesan un job por tick y hacen polling cada 2 segundos — impacto MEDIO/ALTO en ráfagas, esfuerzo MEDIO

**Dónde:** `apps/watchman/internal/interpreter/worker.go:36-47` y `apps/watchman/internal/notification/worker.go:35-46`; intervalos por defecto de 2 s (`config.go:178` y `:186`).

**Por qué es un problema:** dos cuestiones distintas.
- **Techo de throughput:** cada tick procesa **un** job (`processOne`) y espera la respuesta del LLM, cuyo timeout es de 30 s (`config.go:170`). El techo teórico es 30 jobs/minuto y el real, cuando OpenRouter está lento, baja a ~2. Un pico de 500 errores en una aplicación genera un backlog de horas, y las alertas de Telegram llegan tarde — que es exactamente lo que el producto promete no hacer.
- **Carga en reposo:** con la cola vacía, los dos workers consultan la base cada 2 s. Peor, `ClaimNotificationJob` arranca con un `UPDATE ... FROM` sobre `notification_jobs` + `alert_windows` **antes** de intentar tomar un job (`postgres.go:560-562`), y el `SELECT` que sigue (`:572-593`) incluye una subconsulta correlacionada con cinco joins para el rate limit. Eso se ejecuta 43.000 veces por día sin que haya trabajo.

**Fix propuesto:**
- Procesar en bucle hasta que la cola se vacíe (`for { if processOne() == noRows { break } }`) antes de volver a dormir, y subir a N workers concurrentes (3–5) por tipo de job. El `FOR UPDATE SKIP LOCKED` que ya usan ambos claims (`postgres.go:435` y `:593`) hace que esto sea seguro sin cambios en el esquema: la base ya está preparada para competencia entre workers.
- Reemplazar el polling por `LISTEN/NOTIFY` de Postgres, con el ticker como respaldo a intervalo largo (30 s).
- Mover el `UPDATE` de `group_summary` de `:560` a una tarea periódica aparte, en lugar de ejecutarlo en cada intento de claim.

#### P10. Búsqueda `ILIKE '%...%'` sin índice de trigramas — impacto BAJO/MEDIO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/operations.go:118-122`, expuesto como el parámetro `q` de `GET /api/v1/error-groups` (`api.ts:242-245`, usado al armar un incidente).

**Por qué es un problema:** `g.error_type ILIKE '%'||$2||'%' OR g.sample_message ILIKE '%'||$2||'%'` con comodín inicial no puede usar un B-tree. Es un seq scan de `error_groups` por cada tecla si en el futuro se busca en vivo. Hoy la tabla es chica, así que es prevención.

**Fix propuesto:** `CREATE EXTENSION pg_trgm;` y un índice GIN sobre ambas columnas, o `tsvector` si la búsqueda se vuelve una feature de primer orden.

#### P11. N+1 en el endpoint público de status — impacto BAJO/MEDIO, esfuerzo BAJO

**Dónde:** `apps/watchman/internal/store/status.go:69-99` — la consulta de uptime de `:91` está **dentro del bucle** sobre aplicaciones.

**Por qué es un problema:** son 4 consultas extra por request, cada una agregando 30 días de `availability_snapshots`. Y es el único endpoint **sin autenticación** (`httpserver/server.go:70`), sin rate limiting. La cabecera `Cache-Control: public, max-age=30` de `status.go:43` solo ayuda si hay un CDN delante cacheando; el Go igual calcula todo en cada hit que llegue al origen. Ver también §4.A8.

**Fix propuesto:** una sola consulta con `GROUP BY application` para los cuatro uptimes, y cachear el resultado del endpoint en memoria por 30 s (coincidiendo con la cabecera que ya se publica).

---

### Frontend

#### F1. Ningún fetch se cancela: condiciones de carrera que muestran datos incorrectos — impacto MEDIO, esfuerzo BAJO

> ✅ **Hecho (2026-11-30).** Eventos, Bitácora y Detalle de evento cancelan el pedido anterior con `AbortController` al cambiar de filtro, página o id, e ignoran respuestas de pedidos ya cancelados. `EventsPage.test.tsx` reproduce la carrera (respuesta lenta del filtro anterior, rápida del nuevo): con el código viejo la pantalla filtrada por farmami mostraba un evento de prensap; con el arreglo muestra el correcto.

**Dónde:** verificado por grep — **no hay un solo `AbortController` en todo `apps/command-center/src/`**.
- `features/events/EventsPage.tsx:27-41` — el efecto depende de `[filters, offset]` y no tiene función de limpieza.
- `features/operations/OperationsPage.tsx:33-40` — ídem, depende de aplicación/componente/período.
- `App.tsx:34-55` — sesión y overview.

**Por qué es un problema:** es más un bug de correctitud que de velocidad. Al cambiar de filtro dos veces rápido, si la primera respuesta llega después de la segunda, `setData`/`setEvents` la escribe encima y **la pantalla muestra datos que no corresponden al filtro seleccionado**, sin ningún indicio de error. En una herramienta de diagnóstico de producción, mostrar los errores de la app equivocada es un fallo serio. Es tanto más probable cuanto más lentas sean las consultas de P2 y P4.

**Fix propuesto:** `AbortController` por efecto, abortando en el cleanup y pasando la señal a `fetch` en `api.ts:192`; o un guard de secuencia (ignorar la respuesta si no es la del último request emitido). Si se adopta una librería de data fetching (F2), queda resuelto de base.

#### F2. No hay caché ni deduplicación de requests: cada navegación refetchea todo — impacto MEDIO, esfuerzo MEDIO

**Dónde:** `apps/command-center/src/api.ts:191-204` es un wrapper directo de `fetch`; el estado vive en `useState` por página.

**Por qué es un problema:** la navegación entre vistas se hace desmontando componentes (`App.tsx:92-144`), así que volver a una pantalla vuelve a pedir todo desde cero, con pantalla de carga completa cada vez. El overview se recarga en cada transición de autenticación (`App.tsx:41-55`). Combinado con el costo real de P2 y P4, el resultado percibido es una UI que "siempre está cargando".

**Fix propuesto:** adoptar TanStack Query (o SWR) con `staleTime` por tipo de dato: largo para reportes y arquitectura, corto para eventos y salud. Resuelve de paso F1 y da refetch en background, deduplicación y reintentos. Es el cambio de mayor efecto en la sensación de velocidad. Conviene hacerlo en el sprint V2.0 de `v2-corte-1-plan.md`, que ya va a tocar la navegación y a introducir React Router: hacerlo dos veces sería trabajo duplicado.

#### F3. `recharts` domina el bundle — impacto MEDIO, esfuerzo BAJO/MEDIO

**Dónde:** `apps/command-center/package.json` (`recharts: ^3.10.1`); build verificado en `dist/assets/`: `OperationsPage-9pXRi--A.js` = **362 KB** sin comprimir, `index-B4z_XOTW.js` = 222 KB, CSS = 24 KB.

**Por qué es un problema:** el chunk de la Bitácora es más grande que todo el resto de la aplicación junta, para dibujar **un** gráfico de barras con líneas de referencia (`OperationsPage.tsx:127-166`). Lo bueno: ya está correctamente aislado con `lazy()` (`App.tsx:15-19`), así que solo lo paga quien entra a esa pantalla. Pero son ~110 KB gzip para un solo gráfico.

**Fix propuesto:** para un `BarChart` + `ReferenceLine`, un SVG propio (~100 líneas) o una librería liviana (uPlot, ~45 KB) elimina casi todo ese peso. Si se quiere conservar recharts, verificar que la v3 esté tree-shakeando los imports nombrados de `OperationsPage.tsx:2-11` y que `react-is` —hoy dependencia directa en `package.json`— no esté entrando dos veces. Decisión a tomar junto con el sprint V2.2, que va a introducir dependencias 3D con su propio presupuesto de bundle (`v2-visual.md:235`).

#### F4. Siete páginas se importan de forma eager — impacto BAJO, esfuerzo BAJO

**Dónde:** `apps/command-center/src/App.tsx:5-13` importa `ArchitecturePage`, `LoginPage`, `EventDetailPage`, `EventsPage`, `OverviewPage`, `ReportsPage`, `SystemPage` y `StatusPage` en el chunk principal. Solo `OperationsPage` está en `lazy()`.

**Por qué es un problema:** `/status` es público y es la única vista que ven los usuarios anónimos, pero descarga también el login y las seis pantallas privadas (los 222 KB de `index-*.js`). El `App.tsx:22` ya separa ese caso por `pathname`, así que el código está listo para dividirse.

**Fix propuesto:** `lazy()` para cada vista, especialmente separando el árbol público (`StatusPage`) del privado. Con React Router (sprint V2.0) esto sale casi gratis por ruta.

#### F5. Se construye un `Intl.DateTimeFormat` por cada tick del eje — impacto BAJO, esfuerzo TRIVIAL

**Dónde:** `apps/command-center/src/features/operations/OperationsPage.tsx:136-142`.

**Por qué es un problema:** `tickFormatter` instancia un formateador nuevo en cada invocación, y recharts lo llama por tick en cada render y en cada redimensionamiento del `ResponsiveContainer`. Instanciar `Intl.*` es de las operaciones más costosas del runtime de i18n.

**Fix propuesto:** mover el formateador a una constante de módulo (como ya se hace bien en `lib/format.ts`) y reusarlo.

#### F6. El CI no mide el tamaño del bundle — impacto BAJO, esfuerzo BAJO

**Dónde:** `.github/workflows/ci.yml` corre `npm run build` pero no inspecciona la salida; `vite.config.ts` no define `build.rollupOptions.manualChunks` ni ningún límite.

**Por qué es un problema:** sin un presupuesto declarado, el peso crece sin que nadie lo note — y el Corte 1 de v2 va a sumar una escena 3D. `v2-visual.md:235` ya menciona presupuestos de rendimiento como objetivo; conviene tener la medición antes de empezar.

**Fix propuesto:** `rollup-plugin-visualizer` para inspección local y un chequeo de tamaño máximo por chunk en CI que falle el build al excederse.

---

## 3. Ideas a futuro

Estas propuestas **no repiten** lo que ya está planificado en `v2-corte-1-plan.md` y `v2-visual.md` (React Router, faro 3D, fichas operativas, command palette, modo clásico, cortes mobile). Son complementos al producto que ya funciona, apoyados en datos y en infraestructura que ya existen.

### 3.1 Autenticación multiusuario con roles y TOTP

**Qué problema resuelve.** Hoy hay una contraseña única compartida (`auth/service.go:25-33`), lo que impide dar acceso a otra persona sin entregarle la credencial total, no deja rastro de quién hizo qué, y vuelve imposible revocar un acceso puntual. Las notas de incidentes (`incident_entries`) se guardan sin autor, así que la bitácora de postmortems no dice quién investigó. El documento core (`atalaya-core.md`, §8) aceptó el login de un solo usuario como mínimo viable; esto es el paso siguiente natural.

**Qué implica construirla.** Una tabla `users` (email, hash Argon2id, rol, `totp_secret`), migrar `ATALAYA_ADMIN_PASSWORD_HASH` a una fila sembrada, agregar `user_id` a `command_center_sessions` y a `incident_entries`, y dos roles (`admin` / `viewer`, donde viewer no publica en la status page ni cierra incidentes). TOTP con una librería estándar de Go. En el frontend: campo de usuario en `LoginPage.tsx` y mostrar el autor en el detalle de incidentes. Se puede hacer compatible hacia atrás manteniendo el login solo-contraseña mientras no haya usuarios creados.

**Esfuerzo aproximado:** medio — 2 a 3 días, mayormente backend y migraciones. Sustituye también parte del riesgo de §1.2.

### 3.2 Postmortems asistidos por el LLM que ya está integrado

**Qué problema resuelve.** El sistema ya acumula todo lo necesario para un postmortem —`incidents`, `incident_entries` con notas y cambios de estado, `incident_error_groups`, `deployments` correlacionados por tiempo y las interpretaciones de cada error— pero no produce nada con eso. Hoy un incidente cerrado es una lista de notas sueltas que nadie va a releer en seis meses.

**Qué implica construirla.** Un endpoint `POST /api/v1/incidents/{id}/postmortem` que arme el contexto (timeline del incidente, deploys en la ventana, grupos de error afectados, interpretaciones) y pida al Interpreter un borrador estructurado: resumen, impacto, línea de tiempo, causa probable, acciones de seguimiento. Un prompt nuevo en `prompt.py` y una versión nueva de `prompt_version` (el contrato ya versiona prompts, `models.py:29`). Guardar el borrador editable en `incidents`, y renderizarlo en la pantalla de Bitácora con exportación a Markdown.

**Esfuerzo aproximado:** medio — 2 días. Es la feature con mejor relación entre esfuerzo y valor demostrable para portfolio: usa la integración LLM que ya está paga y convierte datos que hoy se desperdician en el artefacto que un equipo de verdad consume.

### 3.3 SLOs y presupuesto de error por aplicación

**Qué problema resuelve.** `availability_probes` se puebla cada minuto para 8 objetivos (`availability/checker.go:18`, `:118-157`) y lo único que se hace con esos datos es un porcentaje de uptime de 30 días en la status page (`store/status.go:91`). No hay forma de responder "¿nos queda margen este mes?" ni de distinguir una caída de 2 minutos de una de 2 horas. Es el salto de "monitoreo" a "gestión de confiabilidad", y es lo que diferencia un dashboard de un command center.

**Qué implica construirla.** Definir objetivos por aplicación (disponibilidad mensual, y opcionalmente una tasa máxima de errores accionables), calcular consumo de presupuesto de error sobre los probes existentes, y una tabla de rollup diario para no recalcular. En la UI, una barra de presupuesto por aplicación con proyección a fin de mes. Alerta por Telegram al quemar el 50/75/100% del presupuesto, reusando la cola de notificaciones.

**Esfuerzo aproximado:** medio — 3 días. No requiere ninguna fuente de datos nueva.

### 3.4 Ingesta por webhook en lugar de polling

**Qué problema resuelve.** El polling cada 120 segundos (`config.go:166`) impone una latencia media de un minuto antes de que un error exista en el sistema, a la que se suma el tiempo de cola del intérprete (P9). Para un error crítico, la alerta puede llegar varios minutos después del impacto. Además, 4+ pollers × 30 requests/hora consumen cuota de la API de Sentry todo el día, aunque no haya errores.

**Qué implica construirla.** Un endpoint `POST /hooks/v1/sentry` que valide la firma HMAC de Sentry, normalice el payload al mismo esquema de `domain.EventBatch` y lo pase por `ImportBatch`. La interfaz `domain.ErrorSource` y el adaptador por fuente que ya existen hacen que el normalizador sea reutilizable casi tal cual. El polling se mantiene como red de seguridad a intervalo largo (10 min) para capturar lo que el webhook pierda — el diseño con checkpoints e idempotencia (`UNIQUE (integration_id, source_event_id)`) ya tolera el solapamiento sin duplicar. Application Insights no tiene webhooks equivalentes, así que Notizap sigue con KQL.

**Esfuerzo aproximado:** medio — 2 a 3 días. Baja la latencia de alerta de minutos a segundos para las tres apps de Sentry.

### 3.5 Agrupación de incidentes entre aplicaciones

**Qué problema resuelve.** Los incidentes son hoy estrictamente por aplicación: `CreateIncident` rechaza grupos de error de apps distintas (`store/operations.go:165-167`). Pero las cuatro apps comparten infraestructura (Railway, Postgres, proveedores externos), así que una caída de un proveedor se vive como cuatro incidentes paralelos sin relación visible, y la causa común solo existe en la cabeza de quien la detecta.

**Qué implica construirla.** Un concepto de "incidente de plataforma" que agrupe incidentes por aplicación, y una señal que lo sugiera automáticamente: picos simultáneos en 2+ apps dentro de la misma ventana, detectables con los datos de la línea de tiempo que ya se calculan. En la UI, una vista que superponga las cuatro series temporales.

**Esfuerzo aproximado:** medio/alto — 4 a 5 días, con cambios de modelo de datos y de UI. Vale la pena solo después de que haya suficiente historia real para que la correlación sea significativa.

### 3.6 Retención en dos niveles con rollups históricos

> ⛔ **Descartado (2026-11-30):** no interesa conservar historial de eventos viejos. La purga de §4.B1 se puede activar tal cual.

**Qué problema resuelve.** La retención es un borrado duro a los 90 días (`EVENT_RETENTION_DAYS`, `retention/worker.go`), así que no hay forma de ver tendencias anuales ni de comparar un mes contra el mismo mes del año anterior. ~~Hoy, además, la purga **no funciona en absoluto** (§4.B1)~~ La purga ya funciona (§4.B1, 2026-11-30) pero quedó **desactivada por defecto** justamente para que esta decisión se tome antes de borrar nada. Es el próximo paso natural para cerrar B1.

**Qué implica construirla.** Antes de purgar, agregar a tablas de rollup diario por aplicación y severidad (conteos, costo LLM, latencias) y conservarlas indefinidamente — son pocos bytes por día. Eso permite borrar los eventos crudos con tranquilidad y además alimenta P4 (el resumen de costos deja de agregar el historial completo) y 3.3 (los SLOs leen los rollups). En la UI, una pantalla de tendencias con comparación entre períodos.

**Esfuerzo aproximado:** medio — 2 a 3 días. Hacerlo junto con §4.B1 evita tocar dos veces el worker de retención.

### 3.7 Endurecimiento de la status page pública como producto

**Qué problema resuelve.** `/status` ya existe y es pública, pero es una vista pasiva: quien quiere saber si Prensapp está caído tiene que acordarse de entrar. Una status page de verdad notifica.

**Qué implica construirla.** Suscripción por email a una aplicación (tabla de suscriptores con confirmación de doble opt-in), notificación al publicar o resolver un incidente —reusando la mecánica de publicación que ya está en `SetIncidentPublication`—, un feed RSS/Atom (trivial sobre `PublicStatus`) y un historial de incidentes navegable más allá de los 30 días actuales (`store/status.go:100`). El envío de email requiere un proveedor nuevo (Resend o similar) y el cuidado correspondiente de no volverse un relay de spam.

**Esfuerzo aproximado:** medio — 3 días, de los cuales buena parte es el flujo de opt-in y la baja de suscripción.

---

## 4. Otros hallazgos

Problemas reales pero que **no** son urgentes como los de §1, separados para no diluir la prioridad.

### A. Seguridad de severidad media

**A1. El frontend se sirve sin ninguna cabecera de seguridad.** `apps/command-center/nginx.conf` no define CSP, HSTS, `X-Frame-Options` ni `X-Content-Type-Options`, y la Pages Function (`functions/api/[[path]].ts`) tampoco agrega nada; no existe archivo `_headers` para Cloudflare Pages. El Watchman sí pone `nosniff`, `X-Frame-Options: DENY` y `Referrer-Policy` (`httpserver/server.go:418-420`), pero solo en respuestas de la API: el HTML que carga el navegador no lleva ninguna. Resultado: el command center se puede embeber en un iframe (clickjacking) y no hay CSP que limite el daño de un XSS futuro. *Fix:* un `_headers` en `apps/command-center/public/` con CSP, HSTS y frame-ancestors, replicado en `nginx.conf` para el entorno Docker.

**A2. No hay protección CSRF; la única defensa es `SameSite=Lax`.** La cookie se emite con `SameSite=Lax` (`httpserver/server.go:182`), lo que bloquea el envío de cookies en POST/PATCH/DELETE cross-site, y la API no habilita CORS. Para la topología actual (frontend y API bajo el mismo origen vía la Pages Function) alcanza. Pero es una sola capa: si en el futuro se agrega un subdominio bajo el mismo dominio registrable, o se habilita CORS para alguna integración, los endpoints de escritura quedan expuestos. *Fix:* patrón double-submit cookie o verificación del header `Origin` en los handlers que mutan estado.

**A3. El token del webhook de Railway viaja en la query string.** `httpserver/operations.go:256` lee el secreto de `?token=`. La comparación es en tiempo constante (bien), y el logger de Atalaya no lo registra porque redacta el path y `r.URL.Path` no incluye la query (`server.go:424-428`). El riesgo es externo: query strings quedan en logs de proxies, CDN y referrers. *Fix:* aceptar el token por header `Authorization` (como ya hace el hook de GitHub Actions en `:241`), manteniendo la query como alternativa solo mientras Railway lo exija.

**A4. `compose.yaml` trae un hash de contraseña por defecto y cookies sin `Secure`.** `compose.yaml:41` embute un hash Argon2id cuya contraseña es `atalaya_local` (documentado en `.env.example`), y `:42` fija `ATALAYA_COOKIE_SECURE: "false"`. Es correcto para desarrollo, pero si alguna vez se levanta este compose en una máquina alcanzable desde la red, el sistema tiene una contraseña conocida y la cookie de sesión viaja en claro. *Fix:* quitar el valor por defecto del hash y dejar que el arranque falle si falta, como ya hace `config.go:223-225`.

**A5. Las sesiones nunca se purgan y no hay revocación masiva.** `command_center_sessions` solo recibe inserts (`store/postgres.go:20-23`); nada borra filas expiradas, no hay límite de sesiones concurrentes ni forma de invalidar todas las sesiones al cambiar la contraseña. Con sesiones de 24 h, una credencial filtrada mantiene acceso hasta un día después de rotarla. *Fix:* sumar un `DELETE FROM command_center_sessions WHERE expires_at < now() - interval '7 days'` al worker de retención que ya existe, y un endpoint de "cerrar todas las sesiones".

**A6. El CI no escanea dependencias ni secretos.** `.github/workflows/ci.yml` corre tests, lint, formato y build para los tres servicios —sólido—, pero no hay `govulncheck`, `npm audit`, `pip-audit`/`uv`, CodeQL ni detección de secretos. Un CVE en pgx, recharts o httpx pasaría inadvertido. *Fix:* agregar `govulncheck ./...` al job de Go, `npm audit --audit-level=high` al de Node, `uv pip audit` al de Python y un escaneo de secretos (gitleaks) sobre el diff de los PR.

**A7. La Pages Function arma la URL destino por concatenación.** `functions/api/[[path]].ts:10` hace `new URL(incoming.pathname + incoming.search, env.WATCHMAN_ORIGIN)`. **Verificado que hoy NO es explotable:** la función está montada en `/api/*`, por lo que `pathname` siempre empieza con `/api/` y se resuelve como ruta absoluta contra el origen, sin poder cambiar el host. (Si la ruta fuera un catch-all de la raíz, un `pathname` que empezara con `//` se interpretaría como URL protocol-relative y la función se convertiría en un proxy abierto que además reenviaría la cookie de sesión del visitante, porque pasa `request.headers` completo en `:18`.) *Fix de defensa en profundidad:* validar `target.origin === new URL(env.WATCHMAN_ORIGIN).origin` antes del `fetch`, y filtrar la lista de headers reenviados en lugar de pasarlos todos.

**A8. El endpoint público de status no tiene límite de tasa y dispara ~6 consultas.** `httpserver/server.go:70` → `store/status.go:34-112`, incluyendo cuatro agregados de 30 días en un bucle (ver §2.P11). Sin autenticación y sin límite, es amplificación barata contra la base. *Fix:* caché en memoria de 30 s (que ya es lo que promete la cabecera `Cache-Control` de `status.go:43`) y rate limit por IP.

**A9. Sobre el archivo `.env` de la raíz.** Existe un `.env` con valores reales en la raíz del repo. **Verificado que está correctamente ignorado** (`.gitignore:9-11`) y que **no está trackeado** (`git ls-files` solo devuelve `.env.example`). No hay secretos en el historial según el escaneo de patrones sobre los archivos trackeados. Se menciona solo para que quede registrado que se revisó. Nota aparte: `.env.example` publica los hostnames de producción de las cuatro apps monitoreadas — información no sensible, pero conviene saber que está ahí.

### B. Bugs de correctitud graves

**B1. La purga de retención nunca borra nada: falla siempre con violación de foreign key.** — 🟡 **Arreglado, desactivado a propósito (2026-11-30).**

> **Qué se hizo:** la migración `00009_retention_cascade.sql` agrega `ON DELETE CASCADE` a `interpretations.error_event_id`, `interpretations.job_id` y a un tercer bloqueo que la auditoría no listaba: `alert_windows.first_interpretation_id` (de `00002`), que habría frenado el borrado de las interpretaciones. Si la purga falla, el worker ahora avisa por Telegram (como mucho una vez por día, porque corre cada 24 h). Verificado contra Postgres real: con un evento de 120 días y toda su cadena (job → interpretación → alert window → notification job), la purga de 90 días borra el evento viejo y su cadena, y conserva intacto el evento reciente. La migración también se revierte sin errores.
>
> **Actualización 2026-11-30:** se decidió no conservar eventos viejos (§3.6 descartado). Para activar la purga basta con setear `EVENT_RETENTION_DAYS` (por ejemplo `90`) en el Watchman en Railway; la primera corrida borra de inmediato todo lo anterior a ese plazo, salvo los eventos vinculados a incidentes.
>
> **Por qué estaba desactivada:** `EVENT_RETENTION_DAYS` pasó a admitir `0` (= sin purga) y ese es ahora el valor por defecto. El repo arrancó el 2026-08-06, así que en producción ya hay eventos de más de 90 días; activar la purga los borraría de inmediato. **Pendiente:** decidir qué se conserva (§3.6) y, recién ahí, setear `EVENT_RETENTION_DAYS` en Railway. **Verificar en Railway que esa variable no esté ya seteada explícitamente a 90**, porque en ese caso la purga se activaría con este deploy.
>
> Texto original de la auditoría:


`store/postgres.go:932-945` ejecuta `DELETE FROM error_events WHERE occurred_at < ...`. Pero `interpretations.error_event_id` referencia `error_events(id)` **sin `ON DELETE CASCADE`** (`migrations/00001:118` — comparar con `interpretation_jobs` en `:91`, que sí lo tiene). En cuanto un evento viejo tiene una interpretación —es decir, casi todos—, el `DELETE` es rechazado por Postgres con error 23503. El worker lo registra como `"failed to purge old events"` (`retention/worker.go:58-60`) y sigue adelante. Consecuencia: **`EVENT_RETENTION_DAYS` no tiene ningún efecto**, la base crece sin límite y la feature de "limpieza automática en segundo plano" del README no existe en la práctica. Y hay un segundo bloqueo detrás del primero: aunque `error_events` cascadeara a `interpretation_jobs`, `interpretations.job_id` también referencia `interpretation_jobs(id)` sin cascada (`00001:117`). *Fix:* decidir la política y hacerla explícita — borrar las interpretaciones junto con sus eventos (migración que agregue `ON DELETE CASCADE` a ambas FK) o, mejor, conservar agregados antes de purgar (§3.6). En cualquier caso, el worker debería alertar por Telegram cuando la purga falla, no solo escribir un log. **Hay que verificar también cuánto creció la base en producción** antes de activar una purga que de golpe borre 90 días de golpe.

**B2. El watchdog de pollers detenidos nunca dispara: consulta una columna que no existe.** — ✅ **Hecho (2026-11-30).**

> **Qué se hizo:** la consulta (`meta/monitor.go`, `stalePollersQuery`) lee `last_attempt_at` desde `source_checkpoints`. Usa `LEFT JOIN` con `COALESCE(c.last_attempt_at, i.created_at)`, así que una integración que nunca se intentó también se detecta como detenida, salvo si se creó hace menos de tres intervalos de polling. Las otras tres consultas del monitor tampoco descartan más sus errores: si una consulta falla, su señal queda en `unknown` con el error como detalle, en lugar de figurar como `healthy`. Verificado contra Postgres real: la consulta vieja falla con `column "last_attempt_at" does not exist` y la nueva cuenta solo la integración detenida, sin marcar ni la viva ni la recién creada.
>
> Texto original de la auditoría:


`meta/monitor.go:130` ejecuta `SELECT count(*) FROM integrations WHERE enabled AND (last_attempt_at IS NULL OR last_attempt_at < $1)`. Pero `last_attempt_at` **no es una columna de `integrations`**: pertenece a `source_checkpoints` (`migrations/00001:32`; el resto del código la usa correctamente desde ahí, p. ej. `store/postgres.go:354` y `:811`). Ninguna migración la agrega a `integrations` — verificado en las ocho. La consulta falla con `column "last_attempt_at" does not exist`, y el error se descarta con `_ =`, así que `stale` queda en 0 **para siempre**. Consecuencias: `Queues["stale_pollers"]` siempre informa 0 y la señal `pollers` siempre figura como `healthy` (`:143`), tanto en `GET /api/v1/system/health` como en la evaluación que decide las alertas de Telegram (`monitor.go:76-78`). **Si un poller se detiene, el sistema que existe para detectarlo dice que todo está bien.** Es el fallo más grave de los tres, porque es exactamente la clase de problema que la meta-observabilidad promete cubrir. *Fix:* cambiar la consulta a `FROM source_checkpoints c JOIN integrations i ON i.id = c.integration_id WHERE i.enabled AND (c.last_attempt_at IS NULL OR c.last_attempt_at < $1)`, dejar de descartar el error (al menos loguearlo) y agregar un test que corra contra el esquema real. Conviene revisar con la misma lupa las otras cuatro consultas de `monitor.go:140-142` que también usan `_ =`.

**B3. La alerta de presupuesto LLM solo se evalúa si una persona abre el Centro de Costos.** — ✅ **Hecho (2026-11-30).**

> **Qué se hizo:** `BudgetMonitor.Run` arranca desde `main.go` y evalúa el presupuesto al iniciar y luego cada 15 minutos. El endpoint `GET /api/v1/system/costs` ahora llama a `Summary`, que solo lee: resuelve también B5. De paso, `telegram.Client.Send` devuelve un error en vez de hacer panic cuando el cliente es nil (Telegram sin configurar). Antes ese caso solo podía romper un request; ahora habría tirado abajo el proceso, porque el chequeo corre en segundo plano.
>
> Texto original de la auditoría:


`costs.BudgetMonitor.CheckBudget` (`costs/budget.go:39-50`) es lo que compara el gasto contra el presupuesto y dispara el aviso al 80%. Verificado por grep: su **único** llamador en producción es el handler HTTP `GET /api/v1/system/costs` (`httpserver/server.go:136`). No hay ticker, no hay worker, no hay nada en `cmd/watchman/main.go:162` más que la construcción del monitor. Es decir: el presupuesto se puede agotar por completo sin ninguna notificación mientras nadie entre a esa pantalla, lo cual contradice la feature 3 del README ("Alertas por Telegram al alcanzar el 80% o 100% del presupuesto mensual"). Agrava §1.1: si alguien abusa del Interpreter, el aviso no llega. *Fix:* arrancar una goroutine en `main.go` que llame a `CheckBudget` cada 15–30 minutos, al estilo de los otros workers. El `maybeAlert` ya tiene cooldown de 24 h y mutex (`budget.go:52-61`), así que es seguro invocarlo periódicamente. Efecto lateral deseable: el handler HTTP deja de tener un efecto secundario (ver B5).

**B4. Ruta de respaldo del endpoint de costos con presupuesto hardcodeado.** — ✅ **Hecho con B3 (2026-11-30):** se eliminó la rama muerta; si no hay monitor configurado, el endpoint responde 503.
`httpserver/server.go:145` llama a `GetCostSummary(ctx, 5.0)` con el valor literal en lugar de `LLM_MONTHLY_BUDGET_USD`. Hoy es código inalcanzable, porque `main.go:168` siempre configura el monitor y la rama de `:135` siempre gana; pero si alguna vez se omite esa configuración, el porcentaje de presupuesto se calcularía contra 5 USD en silencio, sin importar lo configurado. *Fix:* pasar el presupuesto real al servidor o eliminar la rama muerta.

**B5. `GET /api/v1/system/costs` tiene un efecto secundario: puede enviar un mensaje de Telegram.** — ✅ **Hecho con B3 (2026-11-30).**
Cadena: `server.go:136` → `budget.go:46` → `maybeAlert` → `sender.Send`. Un GET no debería provocar un envío a un sistema externo. El cooldown de 24 h evita el abuso, pero cualquier recarga de la pantalla puede disparar un aviso y, al revés, un aviso ya enviado por esa vía suprime el que debería haber mandado una tarea programada. *Fix:* se resuelve con B3 — el monitor periódico alerta, y el handler solo lee.

**B6. La lógica de disponibilidad asume exactamente dos componentes por aplicación.**
`store/status.go:80-88` decide el estado comparando contra el literal 2 (`up == 2`, `down == 2`) y marca `unknown` si hay menos de dos componentes; `availability/checker.go:109-110` hace lo mismo en el snapshot; y `availability.LoadCatalog` exige **exactamente ocho** objetivos o falla el arranque (`checker.go:63-65`). Si una app pasa a tener un solo componente o tres, su estado público queda incorrecto de forma silenciosa (`unknown` o `degraded` permanente), y agregar o quitar un objetivo del catálogo **impide que el Watchman levante el checker**. Es un acoplamiento fuerte a la topología actual (4 apps × 2 componentes), justo cuando `v2-visual.md` planifica cinco "ventanas". Nótese que `availability.Aggregate` (`checker.go:181-204`) ya está escrita de forma genérica y correcta: el bug es que las dos rutas que importan no la usan. *Fix:* reemplazar los literales por `Aggregate` y quitar el requisito de ocho objetivos.

**B7. Condición muerta en la transición de estado de incidentes.**
`store/operations.go:275`: `if current == "investigating" && status == "investigating" || current != "investigating" && status != "investigating"`. La primera mitad ya fue descartada en `:272` por el `current == status → ErrConflict`. No causa un bug observable, pero la condición es difícil de leer y oculta la regla real (solo se permite entrar y salir de `investigating`). *Fix:* reescribirla como una tabla de transiciones válidas explícita.

### C. Pendientes de la auditoría anterior (2026-09) que este documento no listaba

**C1. Ruido en las alertas de salud interna.** — ✅ **Hecho (2026-11-30).**
Había tres fuentes de avisos repetidos o falsos:
- **Falso positivo de `telegram_queue` en cada alerta de evento.** Cada alerta programa un `group_summary` para cuando cierra la ventana de deduplicación (15 min), pero el monitor medía la antigüedad desde `created_at`. A los 5 minutos de cualquier alerta llegaba un "telegram_queue: degradado" y al cerrar la ventana un "recuperado". Lo mismo pasaba con `interpreter_queue` para jobs esperando su backoff de reintento. *Fix:* el atraso y los conteos se miden desde `available_at`, y Telegram tolera 15 min por el rate limit por app.
- **Sin histéresis.** Cada cambio de estado mandaba un mensaje, así que una señal que oscilaba generaba pares degradado/recuperado en cada vuelta. *Fix:* `migrations/00011_health_alert_hysteresis.sql` agrega `alerted_unhealthy`; el monitor avisa solo cuando un estado nuevo se sostiene 3 minutos y difiere del último avisado. De paso, una señal nueva que aparece sana ya no manda un "recuperado".
- **Alerta duplicada del Interpreter.** Cada job fallido encolaba además un `interpreter_degraded` por cada bloque de 30 min, que se sumaba a la señal `interpreter_queue` del monitor. Con la key de OpenRouter revocada, eso era un aviso cada media hora durante semanas. *Fix:* se eliminó ese encolado (y la variable `TELEGRAM_INTERPRETER_ALERT_COOLDOWN_SECONDS`); el aviso sale solo por la señal del monitor, con histéresis.

Verificado contra Postgres real: con un `group_summary` programado a futuro y un job en backoff, las tres señales de cola quedan `healthy`; y la secuencia degradado breve → sostenido → oscilación → recuperado sostenido produce exactamente dos mensajes.

**C2. Reporte diario con números poco confiables.** — ✅ **Hecho (2026-11-30).**
Objetivo acordado: cuántos usuarios distintos usaron cada app en producción en las últimas 24 h (20:00 a 20:00 ARG).
- **Qué estaba mal, confirmado contra la API real de Sentry:** el reporte sumaba las "sesiones" de los backends, que en Sentry son requests (1.534 en farmami-backend y 2.621 en wheelshouse-backend en 24 h) y tapaban por completo a las del frontend (21 en prensap). Tampoco filtraba por entorno, y la ventana era 00:00–20:00.
- **Qué se hizo:** solo se miden los proyectos `frontend`, filtrados por los entornos del catálogo. Se piden usuarios distintos (`count_unique(user)` en Sentry, `dcount(UserId)` en Application Insights) además de las sesiones. La ventana pasa a 20:00–20:00; un nuevo `deliver_until` (medianoche) conserva el plazo de reintento del envío (`migrations/00012`). El reporte y las pantallas del Command Center muestran "N usuarios (M sesiones)", y la tendencia de la ficha de cada app grafica usuarios (los reportes previos quedan como hueco).
- **Hallazgo lateral:** las sesiones del frontend de farmami llegan con entorno `production`, pero el catálogo solo escuchaba `vercel-production`, así que su actividad siempre daba 0 (y en 90 días no entró ningún error de ese proyecto). Se agregaron ambos entornos en `config/sentry-integrations.json`.
- **Precisión por app** (datos reales del 2026-11-30): Notizap cuenta personas reales, logueadas o no (7 usuarios, 14 sesiones). Prensap cuenta los usuarios que su frontend identifica (2 usuarios, 20 sesiones); si tiene páginas públicas, los visitantes anónimos no entran. **Wheels House no identifica usuarios** (sesiones sin usuarios), así que el reporte muestra "usuarios sin identificar". *Pendiente fuera de este repo:* llamar a `Sentry.setUser({ id })` después del login en el frontend de Wheels House (y de Farmami, que todavía no tuvo uso para verificarlo). No hace falta una herramienta de analítica nueva para usuarios logueados; sí la haría falta para contar visitantes anónimos en las apps de Sentry.

**C3. Cursor del poller de Sentry.** — ⛔ Descartado por decisión del usuario (2026-11-30). Guarda el cursor `rel="next"` (más viejo) y recorre el historial antes de volver a la página nueva, así que la latencia crece con el volumen.

---

## Apéndice: lo que se revisó y salió limpio

Para que nadie repita el trabajo:

- **Inyección SQL:** ninguna. Las ~60 consultas de `store/` usan parámetros posicionales de pgx sin excepción. Los dos `fmt.Sprintf` de `postgres.go:200` y `:643` formatean un nombre de tipo de error (`%T`) para un parámetro, no SQL. El único SQL construido por concatenación en Go está en `meta/monitor.go:134`, y el valor interpolado proviene de una lista literal del propio código, no de entrada del usuario.
- **XSS en Telegram:** correcto. `notification/message.go` escapa con `html.EscapeString` todos los campos de origen externo (incluida la salida del LLM) antes de enviarlos con `parse_mode: HTML`, y `reporting.go:169-184` hace lo mismo. Hay un test que lo cubre (`message_test.go:16`).
- **XSS en el frontend:** no hay `dangerouslySetInnerHTML` en todo `src/`. El único `iframe` (`ArchitecturePage.tsx:204`) carga rutas estáticas de una lista literal del mismo origen.
- **Validación de entrada en la API:** sólida. Slugs contra regex (`server.go:332`), UUIDs parseados antes de usarse, severidades y estados contra listas cerradas, períodos restringidos a tres valores (`operations.go:313`), cuerpos JSON limitados en tamaño y con `DisallowUnknownFields`, y límites de longitud en la capa de store (`CreateIncident`, `AddIncidentNote`, `SetIncidentPublication`).
- **Manejo de sesiones:** tokens de 32 bytes de `crypto/rand`, almacenados como SHA-256, cookie `HttpOnly` con `Secure` por defecto en `true`, verificación de expiración y revocación en la consulta.
- **Secretos en el repositorio:** ninguno en archivos trackeados (ver A9).
- **Contrato del Interpreter:** modelos Pydantic estrictos con `extra="forbid"`, límites de longitud y literales cerrados (`models.py`); sanitización de tokens, contraseñas y connection strings antes de enviar al LLM, tanto en Python (`prompt.py:11-31`) como en Go (`sentry/sanitize.go`).
- **Concurrencia de la cola:** correcta. Ambos claims usan `FOR UPDATE SKIP LOCKED`, hay locks de advisory por grupo de error para serializar la creación de ventanas de alerta, y las transiciones de incidentes se hacen bajo `FOR UPDATE`. El diseño soporta más workers de los que hoy se levantan (ver §2.P9).
