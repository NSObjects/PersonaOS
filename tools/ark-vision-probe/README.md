# Ark game vision probe

Manual, opt-in single-image model capability test. It sends one paid request to the official Beijing Ark Responses endpoint, with thinking disabled, streaming enabled and store=false. No Eino, production service, camera, OCR or extra model. Use only screenshots you are authorized to send. The program does not print the request or key; its JSON output contains the model answer.

Run from repository root:

```sh
# Set ARK_API_KEY securely in your shell before running.
go run ./tools/ark-vision-probe -model doubao-seed-2-1-lite-260915 -image /path/to/boss.png
```

Use an enabled visual model ID or endpoint ID. Repeat with the same screenshot and question for a Pro model, then with the same image resized (preserve aspect ratio) and a genuine camera capture. Each run is a separate paid call. Record outputs locally.

## Acceptance

Choose 10 screenshots covering exploration, boss identity, visible health/resources, attack posture, tactical decision and obscured HUD. Establish ground truth before sending each image. Do not put labels or answers in the prompt. Score each answer for visible factual accuracy (20), game state (25), HUD (15), actionable tactical advice (30), and uncertainty handling (10). Treat invented critical facts as failures regardless of total score. Compare native screenshot against VGA/QVGA and actual camera frames. Assess advice against the visible state, not whether it predicted an unobservable future move.

first_event_ms measures time to the first decoded SSE event; first_text_ms measures time to the first non-whitespace answer delta; total_ms ends at response.completed. Timing excludes local file reading and request serialization, includes HTTP connection and network. Usage is the provider's reported usage, not an estimate of image-only tokens. No automated scoring or measured results yet. A successful model probe does not validate Eino ToolResult or end-to-end speech latency.

Official reference: https://docs.volcengine.com/docs/ark/responses-api-deep-thinking?lang=zh
