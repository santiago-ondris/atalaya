import { useState } from 'react'
import type { FormEvent } from 'react'
import { api } from '../../api'
import { SignalFlag } from '../../components/status/SignalFlag'

interface LoginPageProps {
  onSuccess: () => void
}

export function LoginPage({ onSuccess }: LoginPageProps) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [isSubmitting, setIsSubmitting] = useState(false)

  async function handleSubmit(event: FormEvent) {
    event.preventDefault()
    setIsSubmitting(true)
    setError('')

    try {
      await api.login(password)
      onSuccess()
    } catch (err) {
      // 401 es contraseña incorrecta; cualquier otro error (por ejemplo, el
      // servidor ocupado con demasiados intentos a la vez) no es culpa de la clave.
      setError(
        err instanceof Error && err.message === 'unauthorized'
          ? 'La contraseña no coincide.'
          : 'No se pudo iniciar sesión. Probá de nuevo en unos segundos.',
      )
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <main className="login">
      <div className="chart-field" />
      <div className="bearing" />

      <section className="login-copy">
        <h1>Atalaya Login</h1>
        <p>Farito</p>

        <form onSubmit={handleSubmit}>
          <label htmlFor="password">Contraseña</label>
          <div className="login-row">
            <input
              id="password"
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              autoFocus
              autoComplete="current-password"
            />
            <button disabled={isSubmitting}>
              {isSubmitting ? 'Verificando…' : 'Entrar'}
            </button>
          </div>
          {error && (
            <div className="form-error" role="alert">
              {error}
            </div>
          )}
        </form>

        <div className="watch-note">
          <SignalFlag />
          private session
        </div>
      </section>
    </main>
  )
}
