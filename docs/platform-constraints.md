# プラットフォームの制約

新しい機能が OpenShift 上で最初のデプロイから動くように、設計と実装の前に確認するルール。人も AI エージェントも対象。
理由・確認結果・コマンドは [openshift-deploy.md](openshift-deploy.md) にあり、ここには結論だけを書く。

- **共通**：OpenShift の仕組みかアプリの設計によるもの。ROSA でも同じと考えてよい。
- **Sandbox**：Developer Sandbox だけの制限。
- **要再確認**：Sandbox で確認した値。ROSA では環境や構成によって変わりうる（ROSA ではまだ何も試していない）。

## データ（SQLite と PVC）

- **レプリカは 1、`strategy: Recreate`**（共通）。増やしたりローリング更新にしたりしない。ロールアウトのたびに短い停止がある。
- **DB ファイルを開くのはアプリのプロセスだけ**（共通）。別の Pod やジョブから PVC をマウントしない。
  [詳細](openshift-deploy.md#設計判断sqlite-のデータにどう届くか)
- **DB 接続は 1 本**（共通、`store.Open`）。長いトランザクションはアプリ全体を待たせる。`WithTx` の中では必ず渡された `tx` を使う
  （`Store.DB` を使うと、自分が持つ接続を待って止まる）。
- **永続するのは `/data` だけ**（共通）。領収書も DB の中に入るので、データはすべて同じ 1Gi を使う。バックアップはない。
- PVC は RWO の EBS（`gp3`）（要再確認）。同時に 1 つのノードからしかマウントできない。
- **マイグレーションは進む方向だけ**（共通）。`oc rollout undo` でイメージを戻しても DB は戻らないので、1 つ前のバージョンでも
  動く変更にする。マイグレーションは listen 前に終わる必要がある（「ヘルスチェック」の 60 秒）。
- **監査ログは追記専用**（共通）。トリガーが UPDATE / DELETE を拒否し、ハッシュチェーンが全行をつなぐ。削除や書き換えを前提にしない。

## バックグラウンド処理

- **定期処理は CronJob からアプリの HTTP エンドポイントを呼ぶ**（共通）。処理はアプリのプロセスが行う。
  [詳細](openshift-deploy.md#リマインドバッチcronjob)
- **再実行されても困らない処理にする**（共通）。ジョブは再試行するので、完了後に応答だけが失われると 2 回実行される。
  今のリマインドバッチも、この場合は重複しうる。
- **1 回抜けても次の回で追いつく処理にする**（共通）。アプリが止まっている間の実行は失敗し、後から実行されない。
- バッチ用トークン（`EXPENSE_BATCH_TOKEN`）で呼べるのはリマインドの POST だけ（共通）。別のバッチに使うなら、範囲を広げるか
  トークンを分けるかを決める。
- ジョブの Pod には `app.kubernetes.io/component: web` 以外の値を付ける（共通）。Service は `web` の Pod にだけ転送する。

## 設定と Secret

- **設定は ConfigMap `expense-config` だけに置く**（共通）。`configMapGenerator` で作り、`envFrom` で読む。Deployment に値を直接書かず、
  `oc edit configmap` もしない。[詳細](openshift-deploy.md#設定configmap)
- **新しい設定を足すとき**（共通）：コードに安全な既定値を持たせ、base の値と、overlay で上書きするかを決め、ガイドの表に追加する。
- **Secret は `oc create secret` で作り、git に入れない**（共通）。任意の Secret は `optional: true` にし、なくてもアプリが
  起動するようにする。
- 環境変数は起動時にしか読まれない（共通）。Secret を変えたら `oc rollout restart` が必要。

## コンテナ

- **ランダムな UID、グループ 0 で動く**（共通）。`runAsUser` は指定しない。書き込む場所を増やすときは、`Dockerfile` でグループ 0 に
  書き込み権限を付ける。[詳細](openshift-deploy.md#設計上の判断)
- **メモリの上限は 256Mi、CPU は 500m**（要再確認、`deployment-patch.yaml`）。大きなデータを丸ごとメモリに載せない。
- イメージはクラスタ内で amd64 用にビルドされる（要再確認）。バックエンドは `CGO_ENABLED=0` なので、cgo が必要なライブラリは使えない。

## ヘルスチェック

3 つの probe はすべて `/api/health` を使う（共通）。[詳細](openshift-deploy.md#health-checksprobe)

| probe | 失敗すると | 判定まで |
|---|---|---|
| startup | コンテナを再起動 | 60 秒 |
| readiness | トラフィックを止める（Route は 503）。再起動しない | 約 15 秒 |
| liveness | コンテナを再起動 | 約 30 秒 |

- **`/api/health` は軽いままにし、DB や外部サービスを見ない**（共通）。liveness にも使うので、再起動で直らない障害が再起動の
  繰り返しになる。依存先を確認したいときは readiness 専用のエンドポイントを別に作る。
- **起動時の処理（マイグレーション、シード）は 60 秒以内に終える**（共通）。

## ネットワーク

- **TLS は Route（edge）で終わり、アプリには HTTP で届く**（共通）。`r.TLS` では HTTPS か判断できないので `EXPENSE_SECURE_COOKIE` を使う。
- **1 リクエストは 30 秒以内に応答を始める**（要再確認）。OpenShift の Route の既定のタイムアウトは 30 秒。アプリ側は、受信が 30 秒、
  応答の送信が 60 秒まで。長い処理は分割する。Route の値はこの環境では確認していない。
- Route に `host:` を書かない（共通）。OpenShift が自動で付ける。

## ログ

- **`slog` で標準出力に書く**（共通）。クラスタでは 1 行 1 件の JSON。ファイルには書かない。[詳細](openshift-deploy.md#ログ)
- **出さないもの**（共通）：パスワード、Cookie、トークン、リクエストの本文・ヘッダ・クエリ文字列、ログインに失敗したときの入力 ID。
- ログは Pod と一緒に消える（要再確認）。残す必要がある操作は監査ログに記録する。

## ビルドとデプロイ

- **`main` への push で反映されるのはイメージだけ**（共通）。`deploy/` の変更は、マージ後に `make oc-deploy` で適用する。両方が必要な変更は、
  どちらが先に反映されても動くようにする。[詳細](openshift-deploy.md#github-からの自動ビルドwebhook)
- 適用には `make oc-deploy` を使う（共通）。`oc apply -k` を直接実行すると、ビルド元の URL が仮の値のままになる。

## Sandbox だけの制限

- **起動から 12 時間で Pod が止まり、Deployment は 0 レプリカになる。** 再開は `make oc-deploy`。常に動いている前提の機能は確認できない。
- **30 日でリソースもデータも消える。** [再デプロイの手順](openshift-deploy.md#30-日リセット後の再デプロイ)
- **namespace の CPU・メモリ・ストレージにクォータがある。** Pod や PVC を増やす前に `oc describe quota` で確認する。

## public リポジトリ

クラスタの URL、Route のホスト名、namespace、トークンを書かない（共通）。ルールは [AGENTS.md](../AGENTS.md)。
