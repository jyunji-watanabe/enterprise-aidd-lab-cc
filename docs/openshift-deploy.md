# OpenShift（Red Hat Developer Sandbox）へのデプロイ

Kustomize で `deploy/base`（環境共通）と `deploy/overlays/sandbox`（Sandbox 固有）を組み合わせてデプロイする。
後で ROSA 用の overlay を追加しても base はそのまま使える構成にしている。

> **このリポジトリは public。** クラスタ API URL・Route のホスト名・namespace・トークンをコミットしたり、
> Issue / PR に貼ったりしないこと。`<SANDBOX_API_URL>`, `<NAMESPACE>`, `<ROUTE_HOST>`, `<TOKEN>` に置き換える。

## 全体の流れ

```
Web コンソール ──(Copy login command)──▶ dev container: oc login
                                              │
                         make oc-deploy  ─────┤  Kustomize で base + overlay を合成して oc apply
                                              │  → ImageStream, BuildConfig, PVC, Deployment, Service, Route
                         make oc-build   ─────┘  コミット済みのソースをアップロード
                                                  → クラスタ（amd64）で Dockerfile をビルド → expense:latest
                                                  → イメージトリガーで Deployment が自動ロールアウト
                         make oc-url             → 生成された Route の URL を表示
```

| ファイル | 内容 |
|---|---|
| `deploy/base/deployment.yaml` | 1 レプリカ・`strategy: Recreate`（SQLite は複数 Pod で共有不可）、port 8080、`/api/health` の readiness/liveness probe、PVC を `/data` にマウント |
| `deploy/base/pvc.yaml` | `expense-data`（RWO 1Gi、StorageClass はクラスタのデフォルト） |
| `deploy/base/service.yaml`, `route.yaml` | Route は TLS edge・`host:` なし（OpenShift が自動生成） |
| `deploy/overlays/sandbox/` | ImageStream・BuildConfig（クラスタ内ビルド）、リソース要求/制限、イメージトリガー、`EXPENSE_SEED=true` |
| `deploy/overlays/sandbox/local.env` | git 管理外。`NAMESPACE=...` を書く（`local.env.example` をコピー） |

## 前提

- **`oc` は dev container に入っている**（`.devcontainer/Dockerfile` でバージョン固定・チェックサム検証）。
  `oc version` でクライアントとクラスタのバージョン差がマイナー 1 つ以内であることを確認する。
  dev container を使わない場合は Mac に `brew install openshift-cli` でもよい。
- Developer Sandbox のアカウント（30 日ごとにリセットされる）。

## 初回デプロイ

1. **ログイン**：Sandbox の Web コンソール右上のユーザーメニュー →「Copy login command」→「Display Token」。
   表示された `oc login --token=<TOKEN> --server=<SANDBOX_API_URL>` を dev container のターミナルで実行する。
   トークンは dev container 内の `~/.kube/config` にだけ保存される（ホストの `~/.kube` はマウントしない）。
2. **namespace を設定**：
   ```bash
   cp deploy/overlays/sandbox/local.env.example deploy/overlays/sandbox/local.env
   oc project -q          # 表示された名前を local.env の NAMESPACE= に書く
   ```
3. **マニフェストを適用**：
   ```bash
   make oc-deploy         # = oc apply -k deploy/overlays/sandbox -n <NAMESPACE>
   ```
   この時点ではイメージがまだ無いので Pod は `ImagePullBackOff` になるが、次のビルドで解消する。
   適用前に中身を確認したいときは `kubectl kustomize deploy/overlays/sandbox`。
4. **イメージをビルド**：
   ```bash
   make oc-build          # = oc start-build expense --from-repo=. --follow + rollout status
   ```
   `--from-repo=.` は **コミット済みの HEAD** だけをアップロードする（`node_modules` 等は送られない）。
   未コミットの変更は含まれないので、先にコミットすること。
5. **動作確認**：`make oc-url` で表示された URL をブラウザで開き、シード済みアカウント
   （例: `employee1` / `Passw0rd!`、一覧は README の「テスト用ログインアカウント」）でログインする。

コードを変更した後は `make oc-build` だけでよい（ビルド完了でイメージトリガーが Deployment を更新する）。
マニフェストを変更した場合は `make oc-deploy`。

## 設計上の判断

- **イメージはクラスタ内でビルドする（BuildConfig, Docker strategy, Binary source）。**
  Apple Silicon の Mac でビルドしたイメージは arm64 だが、Sandbox のノードは amd64 なので、そのまま push すると
  `exec format error` で起動しない。クラスタ内ビルドならローカルのアーキテクチャに関係なく、外部レジストリの
  アカウントや公開イメージも不要。GitHub からのビルド + Webhook は #6 で扱う。
- **ImageStream / BuildConfig は overlay 側に置く。** ROSA ではビルド済みイメージをレジストリから取得する可能性が
  高いため、base はイメージの出どころに依存させない。
- **`EXPENSE_SEED=true` のままにする。** シードは DB が空（ユーザー 0 件）のときだけ実行されるので、
  再起動や再デプロイでデータが上書きされることはない。
- **namespace はコミットしない。** `oc apply -k ... -n <NAMESPACE>` で渡す（Makefile は `local.env` から読む）。
- **ランダム UID への対応。** OpenShift は任意の UID・グループ 0 でコンテナを起動する。`Dockerfile` で `/data` を
  `app:0`・`775` にしているので、PVC 上に `expense.db` を作成できる。確認方法：
  ```bash
  oc exec deploy/expense -n <NAMESPACE> -- id          # uid=1000xxxxxx gid=0(root) ...
  oc exec deploy/expense -n <NAMESPACE> -- ls -l /data # expense.db がある
  ```
- Secure cookie の有効化と ConfigMap 化は #4 で扱う。

## データの永続性の確認

アプリで申請を 1 件作成してから：
```bash
oc rollout restart deployment/expense -n <NAMESPACE>
oc rollout status deployment/expense -n <NAMESPACE>
```
再度ログインして、作成した申請が残っていることを確認する。

## 30 日リセット後の再デプロイ

Sandbox がリセットされるとリソースもデータも消える。上の「初回デプロイ」の 1〜5 をそのまま繰り返す
（新しいトークンでログインし直し、namespace が変わっていれば `local.env` を更新する）。DB は空から再シードされる。

## 既知の問題・トラブルシューティング

- **ビルドが OOMKilled になる**：`npm ci` と Go のビルドはメモリを使う。`deploy/overlays/sandbox/buildconfig.yaml`
  の `resources.limits.memory` を上げる（namespace のクォータ内で）。クォータは `oc describe quota -n <NAMESPACE>`。
- **ベースイメージの pull が失敗する（Docker Hub のレート制限）**：`node`, `golang`, `alpine` は docker.io から取得する。
  時間をおいて `make oc-build` を再実行する。
- **`make oc-deploy` の再実行でロールアウトが 1 回起きる**：Deployment の `image: expense:latest` が適用し直されるため。
  動作に問題はない。
- **ログ確認**：`oc logs -f bc/expense`（ビルド）、`oc logs deploy/expense`（アプリ）、`oc get events --sort-by=.lastTimestamp`。
- `oc` の出力を Issue / PR に貼るときは、API URL・Route ホスト・namespace を伏せ字にすること。
