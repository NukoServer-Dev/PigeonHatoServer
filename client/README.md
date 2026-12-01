# Pigeon Hato Online Co-op (Chrome 拡張)

元ゲームの JavaScript を解析し、ページのグローバル変数 (`hato` / `food` / `stage`) を直接フックして協力プレイを実現する Manifest V3 拡張です。

## インストール

1. Chrome で `chrome://extensions` を開き、「デベロッパー モード」を ON にします。
2. 「パッケージ化されていない拡張機能を読み込む」でこの `client/` フォルダーを選択します。
3. 拡張機能のオプションでマッチングサーバーを設定します (例: `ws://localhost:5000`、本番は `wss://game.example.com`)。
4. https://www.gamedesign.jp/games/pigeon/ を開くと、右上に操作パネルが表示されます。

## 遊び方

- **サーバー接続** → **クイック参加** または **部屋作成** / 6桁コードで **参加**。
- 部屋の最古参加者がホストになり、ゲームのシミュレーションを担当します。
- クリックでエサを投げ、マウス移動で鳩を驚かせる挙動は、他のプレイヤーにも同じ入力として届きます。
- ホストが退出すると自動的にホストが移ります (サーバーが保持する最後の検証済み状態から再開)。

## 構成

| ファイル | 役割 (実行コンテキスト) |
| --- | --- |
| `manifest.json` | MV3 定義、content script、web accessible resource |
| `content.js` | 隔離ワールド: WebSocket、WebRTC、UI、検証、ブリッジ |
| `inject.js` | ページワールド: ゲーム関数フック、状態の読み書き、描画、ハッシュ計算 |
| `options.html/js` | サーバー URL / 表示名の設定 |
| `popup.html/js` | ツールバーからの設定 |

### 通信の流れ

```
click/move
  inject.js (page) --postMessage--> content.js --WebSocket--> server
                                                          | validate + seq
                                                          v
  host content.js <--WebSocket-- input --inject.js (host) がシミュレーション適用
       |
       +-- WebRTC DataChannel --> peer content.js --postMessage--> inject.js (peer) が描画
       |
       +-- WebSocket state_report --> server (物理・範囲・速度チェック / ハッシュ保存)
                                          ^
  peer content.js --WebSocket state_attest --+  (受信ハッシュの証言 / 不一致でキック)
```

- ゲーム状態は **WebRTC DataChannel** でピア同士が直接やり取りします (サーバーは中継しません)。
- サーバーはシグナリング、入力の検証採番、状態レポートの監視だけを行います。
- 時計ずれや Async なハッシュ計算に依存しないよう、入力の重複は `nonce`、状態の一致は `tick` + SHA-256 で判定します。

## 注意点

- 現在の ICE 設定は Google の公共 STUN のみです。Symetric NAT 等で接続できない場合は、TURN サーバーを追加してください。
- `web_accessible_resources[].matches` は Chrome MV3 の仕様でパスが `/*` のみ有効です。ゲームページの絞り込みは `content_scripts.matches` 側で行っています。
- 元サイトの DOM / グローバル変数名に依存しているため、サイト側の更新で動作しなくなる可能性があります。
- `inject.js` はページワールドで動くため、ページ側スクリプトから改変される可能性があります。アンチチートの最終判断はサーバー側で行ってください。
