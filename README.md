# PigeonHatoServer

「鳩」(https://www.gamedesign.jp/games/pigeon/) を最大4人でオンライン協力プレイするための拡張機能とマッチングサーバーです。

- [`server/`](server/README.md) — Go 製マッチング / シグナリング / アンチチートサーバー
- [`client/`](client/README.md) — Chrome 拡張 (Manifest V3)。WebRTC DataChannel でピア同士が直接通信します。

## クイックスタート

```powershell
cd server
$env:SESSION_SECRET = "change-me-to-a-long-random-secret"
go run .
```

別のターミナルで `go test ./...` を実行すると、アンチチート / 部屋管理 / WebSocket フローのテストが通ります。

Chrome で `client/` を「パッケージ化されていない拡張機能」として読み込み、オプションのサーバー URL に `ws://localhost:5000` を設定してゲームページを開いてください。

## 設計概要

```
   player A                 player B
  +--------+                +--------+
  |inject  |                |inject  |
  |content |                |content |
  +---+----+                +----+---+
      | WebSocket                |
      +----------> Go <----------+   match / signal / validate
      |                           |
      +--- WebRTC DataChannel ---+   authoritative snapshots (P2P)
```

ゲーム本体はホストのブラウザで動き、サーバーは状態を検証・監視するだけです。詳細は各 README を参照してください。
