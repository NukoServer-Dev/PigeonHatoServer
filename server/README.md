# Pigeon Hato Server

「鳩」(https://www.gamedesign.jp/games/pigeon/) の最大4人協力プレイを支える Go 製マッチング / シグナリング / アンチチートサーバーです。

## 役割

```
[Browser A] ---- WebSocket ----> [Go Server]
      |                            |  (room, signaling, validation)
      |  WebRTC DataChannel (state snapshots)
      +--------------------------> [Browser B]
```

- **Go サーバー**: セッション発行、部屋作成 / 参加 / クイックマッチ、WebRTC シグナリング中継、入力の検証採番、ホスト状態レポートの検証、ハッシュ照合、キック / BAN。ゲームシミュレーション自体は行いません。
- **ホスト (部屋の最古参加者)**: オリジナルの `game_main()` をそのまま回し、状態スナップショットを DataChannel でピアへ配信します。
- **ピア**: 受け取ったスナップショットを描画するだけです。入力はサーバー経由でホストへ届きます。

## ディレクトリ

| パス | 内容 |
| --- | --- |
| `main.go` | 起動、 Graceful Shutdown、ルーティング |
| `config/` | 環境変数の読み込みと検証 |
| `api/` | REST (`/api/health`, `/api/session`, `/api/config`) |
| `ws/` | WebSocket ハンドラ、プロトコル、シグナリング、入力 / 状態処理 |
| `rooms/` | 部屋管理、コード生成、ホスト選出 |
| `anticheat/` | 入力 / スナップショット検証 |
| `security/` | HMAC セッショントークン、状態ハッシュ |
| `ratelimit/` | トークンバケット |
| `netutil/` | クライアント IP 抽出 |
| `models/` | 共有データ構造 |

## 起動

```powershell
# 開発
$env:SESSION_SECRET = "dev-secret-change-me-0123456789"
go run .

# テスト
go test ./...
```

Docker:

```powershell
docker build -t pigeonhato .
docker run -e SESSION_SECRET=$(openssl rand -hex 32) -p 5000:5000 pigeonhato
```

## REST API

| メソッド | パス | 説明 |
| --- | --- | --- |
| GET | `/api/health` | 稼働状況、接続数、部屋数 |
| POST | `/api/session` | IP 束縛の短期トークンを発行 |
| GET | `/api/config` | クライアント用の安全な設定 |

## WebSocket `/ws`

クライアントは最初に `hello` を送ります。

```json
{"type":"hello","token":"...","version":1,"name":"鳩太郎"}
```

主なクライアント → サーバー:

| type | 内容 |
| --- | --- |
| `create_room` / `join_room` / `quick_match` / `leave_room` | マッチング操作 |
| `signal` | WebRTC offer / answer / candidate を `to` へ中継 |
| `input` | `kind` (`click`/`move`), `x`, `y`, `nonce`, `ct` |
| `state_report` | ホストのみ。完全なスナップショット |
| `state_attest` | ピアのみ。受信したスナップショットの `tick` と `hash` |
| `pong` | JSON ハートビート応答 |

主なサーバー → クライアント:

`welcome`, `room_state`, `peer_joined`, `peer_left`, `signal`, `input`, `host_change`, `state_ack`, `warning`, `notice`, `kick`, `ping`, `error`, `left`

`input` はサーバーが検証・採番して部屋全員へブロードキャストします。ホストは自分自身の入力を楽観適用し、`nonce` で重複を除外します。

## アンチチート

サーバーはゲームの結果を直接計算しませんが、以下を強制します。

1. **セッション束縛**: HMAC-SHA256 署名トークン。IP ハッシュ・有効期限・nonce を内包し、改ざん / 横替え / 期限切れを拒否。
2. **メッセージ検証**: `DisallowUnknownFields` による厳格 JSON、サイズ上限、未認証メッセージの拒否、TCP レベルの ping/pong + JSON ハートビート。
3. **レート制限**: 接続試行、Room 作成/IP、メッセージ種別、クリック 8/s、移動 12/s、合計 24/s。移動は最小距離もチェック。
4. **入力検証**: 座標が 640x560 キャンバスの範囲内、kind の列挙、nonce 形式、時計のズレ。
5. **状態検証 (ホスト)**: 鳩 ≤30 / 餌 ≤20、全フィールドが有限かつ範囲内、tick 単調増加、鳩は消滅しない、スポーン数と移動速度 (6.5px/frame + 余裕) の上限。
6. **状態ハッシュ照合**: ホストは P2P で送ったスナップショットと同じ `hash` をサーバーへ報告し、ピアは受け取ったハッシュを証言します。不一致は全員に警告、3 回でキック + 一時 BAN。ホストがサーバーとピアで別の状態を送る「分裂攻撃」も検出できます。
7. **ホスト昇格**: ホストが切断 / BAN された場合、最古の参加者が新しいホストになり、サーバーが最後に検証したスナップショットから再開します。

> 完全に信頼できる競技運営には、サーバー側での決定論的リプレイ検証と TURN サーバーの併用を推奨します。現在の設計は「ホスト権威 + サーバー監視」です。

## 本番運用

- `SESSION_SECRET` を必ず設定してください (未設定の場合は起動ごとにランダム生成され、再起動で全セッションが無効になります)。
- TLS はリバースプロキシ (nginx / Caddy / Cloudflare) で終端し、クライアントは `wss://` で接続してください。
- `ALLOWED_ORIGINS` で `chrome-extension://<extension-id>` と管理画面のオリジンを指定してください。
- WebSocket はブラウザから直接接続するため、プロキシで `Upgrade` ヘッダーを許可してください。
- 複数インスタンスで動かす場合は、共有 Redis 等の room/session/ban ストアへの差し替えが必要です (現在はプロセス内状態)。
- 厳しい NAT 環境を支援するため、クライアントに TURN 設定 (あなたの TURN サーバー) を渡す拡張が必要です。

## ライセンス

リポジトリの LICENSE に従います。
