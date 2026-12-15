# Vault Pulse

**Vault Pulse** is a stateless Go HTTP edge telemetry application paired with a self-hosted HTML/CSS/vanilla JS interface.

## Core Capabilities
- **Overview (`/`)**: Features a navy and crimson header with a circular 3-column SVG seal, a live pulse waveform SVG graphic, a scrolling live status console, and interactive node pulse monitors.
- **AI Gateway (`/chat`)**: Reads `VK_LLM_*` environment variables when configured; safely reports `"AI not configured"` and disables submission without crashing when unset.
- **Mail Relay (`/mail`)**: Reads `VK_MAIL_*` environment variables when configured; disables the form when unset.
- **Environment Presence (`/app`)**: Reports `SET` or `UNSET` presence for `DATABASE_URL`, `REDIS_URL`, and `RUSTFS_*` variables without ever exposing secret values.
- **Authentication Flow (`/login` & `/logout`)**: Enables SSO redirection only when both `VK_AUTH_URL` and `VK_AUTH_PATH` are set; bypasses authentication cleanly when unset.
- **Health & Readiness (`/healthz` & `/readyz`)**: Registered prior to application routes or auth middleware, returning HTTP `200` when healthy and ready.
- **Localization**: Defaults to Turkish (`tr`) and supports English (`en`) via `?lang=` query parameter or the `vp_lang` cookie using self-hosted `Red Hat Display` and `Red Hat Text` fonts under `/static/fonts/`.
