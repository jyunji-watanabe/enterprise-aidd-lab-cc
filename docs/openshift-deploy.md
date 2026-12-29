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
                                              │  → ImageStream, BuildConfig, PVC, ConfigMap, Deployment, Service, Route, CronJob
                         make oc-build   ─────┘  コミット済みのソースをアップロード
                                                  → クラスタ（amd64）で Dockerfile をビルド → expense:latest
                                                  → イメージトリガーで Deployment が自動ロールアウト
GitHub の main へ push ──(Webhook)──▶ クラスタが GitHub のソースをビルド → 同じく自動ロールアウト
                         make oc-url             → 生成された Route の URL を表示
```

| ファイル | 内容 |
|---|---|
| `deploy/base/deployment.yaml` | 1 レプリカ・`strategy: Recreate`（SQLite は複数 Pod で共有不可）、port 8080、`/api/health` の startup/readiness/liveness probe（「Health checks」参照）、PVC を `/data` にマウント |
| `deploy/base/pvc.yaml` | `expense-data`（RWO 1Gi、StorageClass はクラスタのデフォルト） |
| `deploy/base/service.yaml`, `route.yaml` | Route は TLS edge・`host:` なし（OpenShift が自動生成） |
| `deploy/base/cronjob.yaml` | 平日 9:00 にリマインドバッチを実行（「リマインドバッチ（CronJob）」参照） |
| `deploy/base/kustomization.yaml` | `configMapGenerator` で ConfigMap `expense-config-<hash>` を生成（「設定（ConfigMap）」参照） |
| `deploy/overlays/sandbox/` | ImageStream・BuildConfig（クラスタ内ビルド）、Webhook 用 RoleBinding、リソース要求/制限、イメージトリガー、`EXPENSE_SEED=true`・`EXPENSE_SECURE_COOKIE=true` |
| `deploy/overlays/sandbox/local.env` | git 管理外。`NAMESPACE=...` を書く。ビルド元を変える場合は `BUILD_GIT_URL` も（`local.env.example` をコピー） |

## 前提

- **`oc` は dev container に入っている**（`.devcontainer/Dockerfile` でバージョン固定・チェックサム検証）。
  `oc version` でクライアントとクラスタのバージョン差がマイナー 1 つ以内であることを確認する。
  dev container を使わない場合は Mac に `brew install openshift-cli` でもよい。
- Developer Sandbox のアカウント（30 日ごとにリセットされる）。
- GitHub アカウント。`main` への push で自動ビルドするには、Webhook を登録できる自分のリポジトリ（fork）が必要。
- dev container を使う場合は Docker と VS Code（Dev Containers 拡張）。

## 初回デプロイ

1. **fork して clone する**：GitHub でこのリポジトリを fork し（public のまま）、**自分の fork** を clone する
   （このリポジトリの管理者は fork せず、そのまま clone する）。
   ```bash
   git clone https://github.com/<GITHUB_USER>/enterprise-aidd-lab-cc.git
   cd enterprise-aidd-lab-cc
   git remote get-url origin   # 自分の fork の URL が表示される（これがビルド元になる）
   ```
   VS Code でフォルダを開き、「Dev Containers: Reopen in Container」を実行する。以降のコマンドは dev container の
   ターミナルで、リポジトリのルートから実行する。
2. **ログイン**：Sandbox の Web コンソール右上のユーザーメニュー →「Copy login command」→「Display Token」。
   表示された `oc login --token=<TOKEN> --server=<SANDBOX_API_URL>` を dev container のターミナルで実行する。
   トークンは dev container 内の `~/.kube/config` にだけ保存される（ホストの `~/.kube` はマウントしない）。
3. **namespace を設定**：
   ```bash
   cp deploy/overlays/sandbox/local.env.example deploy/overlays/sandbox/local.env
   oc project -q          # 表示された名前を local.env の NAMESPACE= に書く
   ```
   ビルド元のリポジトリは設定しなくてよい。`make oc-deploy` が、この clone の `origin` の URL を BuildConfig に入れる
   （fork を clone していれば fork、SSH の URL は HTTPS に変換）。ブランチは `main`。
   `origin` 以外のリポジトリや別のブランチをビルドするときだけ、`local.env` に `BUILD_GIT_URL` / `BUILD_GIT_REF` を設定する。
4. **バッチ用トークンの Secret を作る**（git の外で作り、値は表示も保存もしない）：
   ```bash
   oc create secret generic expense-batch --from-literal=token="$(openssl rand -hex 32)" -n <NAMESPACE>
   ```
5. **マニフェストを適用**：
   ```bash
   make oc-deploy         # overlay を合成し、Git URL を入れて oc apply
   ```
   この時点ではイメージがまだ無いので Pod は `ImagePullBackOff` になるが、次のビルドで解消する。
   適用前に中身を確認したいときは `kubectl kustomize deploy/overlays/sandbox`（Git URL は置き換え前の仮の値が出る）。
   ビルド元が自分のリポジトリになっていることを確認する：
   ```bash
   oc get bc expense -n <NAMESPACE> -o jsonpath='{.spec.source.git.uri} {.spec.source.git.ref}{"\n"}'
   ```
   適用には必ず `make oc-deploy` を使う。`oc apply -k` を直接実行すると Git URL が仮の値のままになり、GitHub からのビルドは失敗する。
6. **GitHub の Webhook を登録**：「GitHub からの自動ビルド（Webhook）」の「設定」を行う（fork の場合は**自分の fork** に登録する）。
7. **イメージをビルド**：
   ```bash
   make oc-build          # = oc start-build expense --from-repo=. --follow + rollout status
   ```
   `--from-repo=.` は **コミット済みの HEAD** だけをアップロードする（`node_modules` 等は送られない）。
   未コミットの変更は含まれないので、先にコミットすること。
8. **動作確認**：`make oc-url` で表示された URL をブラウザで開き、シード済みアカウント
   （例: `employee1` / `Passw0rd!`、一覧は README の「テスト用ログインアカウント」）でログインする。

コードの変更は `main` に push（PR をマージ）すれば自動で反映される。`main` に入れる前のコミットを試すときは `make oc-build`。
マニフェストを変更した場合は `make oc-deploy`。

## 設計上の判断

- **イメージはクラスタ内でビルドする（BuildConfig, Docker strategy）。**
  Apple Silicon の Mac でビルドしたイメージは arm64 だが、Sandbox のノードは amd64 なので、そのまま push すると
  `exec format error` で起動しない。クラスタ内ビルドならローカルのアーキテクチャに関係なく、外部レジストリの
  アカウントや公開イメージも不要。ソースは GitHub の `main`（「GitHub からの自動ビルド（Webhook）」参照）。
- **ImageStream / BuildConfig は overlay 側に置く。** ROSA ではビルド済みイメージをレジストリから取得する可能性が
  高いため、base はイメージの出どころに依存させない。
- **Sandbox では初回デプロイ後も `EXPENSE_SEED=true` のままにする。** シードは DB が空（ユーザー 0 件）のときだけ
  実行されるので、再起動や再デプロイでデータが上書きされることはない。ユーザー登録機能がないため、30 日リセットで
  DB が空になったときにシードがないと誰もログインできない。
  一方 **base は `false`**。シードは README に公開しているパスワードのユーザーを作るので、必要な overlay だけが有効にする。
- **namespace はコミットしない。** `make oc-deploy` が `local.env` から読み、`oc apply -n` で渡す。
- **ビルド元の URL もコミットしない。** `buildconfig.yaml` には解決できない仮の URL を置き、`make oc-deploy` が `origin` の URL に
  置き換える。特定のリポジトリを既定値にすると、fork で設定を忘れたときに他人のリポジトリを気づかずビルドしてしまうため。
- **ランダム UID への対応。** OpenShift は任意の UID・グループ 0 でコンテナを起動する。`Dockerfile` で `/data` を
  `app:0`・`775` にしているので、PVC 上に `expense.db` を作成できる。確認方法：
  ```bash
  oc exec deploy/expense -n <NAMESPACE> -- id          # uid=1000xxxxxx gid=0(root) ...
  oc exec deploy/expense -n <NAMESPACE> -- ls -l /data # expense.db がある
  ```

## GitHub からの自動ビルド（Webhook）

`main` に push すると GitHub がクラスタの Webhook を呼び、BuildConfig `expense` が GitHub の `main` をビルドする。
新しい `expense:latest` ができると、イメージトリガーが Deployment をロールアウトする。

- **匿名アクセスの許可**：GitHub は OpenShift にログインせずに呼ぶ。OpenShift 4.16 以降、匿名の Webhook 呼び出しは既定で 403 になるので、
  `webhook-rolebinding.yaml` で `system:unauthenticated` に ClusterRole `system:webhook` を付ける（この namespace だけ）。
  Sandbox のユーザー権限で作成できることを確認した（2026-12）。
- **push されたリポジトリの確認はしない**：Webhook を別のリポジトリに登録しても、ビルドされるのは常に BuildConfig の Git URL。
  `make oc-deploy` が表示するビルド元と、Webhook の登録先は同じリポジトリにそろえる。
- **ビルドを守るのは secret**：匿名でも Webhook の URL までは届くが、URL 内の secret が一致しなければビルドは始まらない。
  **URL 自体が機密情報**なので、コミットも、Issue / PR への貼り付けもしない。
- **`make oc-build` も使える**：アップロードしたソースが、そのビルドに限り GitHub のソースの代わりに使われる。
  次に `main` へ push されると `main` の内容に戻る。
- **自動で反映されるのはイメージだけ**：`deploy/` の変更は、これまでどおり `make oc-deploy` で適用する。
- `main` への push は、ドキュメントだけの変更でもビルドが走る。CI の結果は待たない（CI は PR のマージ前に確認する）。

### 設定

1. **Secret を作る**（`make oc-deploy` の前後どちらでもよい。キー名は `WebHookSecretKey` 固定）：
   ```bash
   oc create secret generic expense-github-webhook \
     --from-literal=WebHookSecretKey="$(openssl rand -hex 32)" -n <NAMESPACE>
   ```
2. **Webhook の URL を表示する**（secret を含むので、GitHub の設定画面にだけ貼る）：
   ```bash
   echo "$(oc whoami --show-server)/apis/build.openshift.io/v1/namespaces/<NAMESPACE>/buildconfigs/expense/webhooks/$(oc get secret expense-github-webhook -n <NAMESPACE> -o jsonpath='{.data.WebHookSecretKey}' | base64 -d)/github"
   ```
3. **GitHub に登録する**：ビルド元のリポジトリ（fork の場合は自分の fork）の Settings → Webhooks → Add webhook

   | 項目 | 値 |
   |---|---|
   | Payload URL | 2 で表示した URL |
   | Content type | `application/json` |
   | Secret | 空欄（OpenShift は URL 内の secret で確認する） |
   | SSL verification | 有効のまま |
   | Events | Just the push event |

4. **届くことを確認する**：登録すると GitHub が `ping` を送る。Webhook の「Recent Deliveries」で応答が 200 ならよい（`ping` ではビルドは始まらない）。

### 確認：別のリポジトリからデプロイする

fork の代わりに、このリポジトリのコピーを別の public リポジトリとして作り、そこから clone して試した（2026-12）。

- `make oc-deploy` は、git 管理下のファイルを編集しなくても、コピーの URL を BuildConfig に設定した。
- コピーに Webhook を登録して `main` に push すると、コピーにしかないコミットがビルドされ、`Complete` になった（約 4 分半）。

`oc get builds -w` では、ビルドの完了後に古いビルドの行がもう一度出ることがある。再実行ではなく、履歴の上限
（`successfulBuildsHistoryLimit: 2`）を超えたビルドが削除されたことを示す。

### 既存の BuildConfig（Binary source）からの移行

以前の BuildConfig がある環境では、source の `binary` と `git` が衝突して `make oc-deploy` がエラーになる。一度だけ作り直す
（ビルド履歴は消えるが、イメージと動作中のアプリには影響しない）：
```bash
oc delete buildconfig expense -n <NAMESPACE> && make oc-deploy
```

## 設定（ConfigMap）

`EXPENSE_*` の設定はすべて ConfigMap に置き、Deployment は `envFrom` で読み込む（Deployment に値は書かない）。
base の値を overlay が `behavior: merge` で上書きする。

| 変数 | base | sandbox | 内容 |
|---|---|---|---|
| `EXPENSE_ADDR` | `:8080` | 〃 | listen アドレス。変えるなら `containerPort` と Service も合わせる |
| `EXPENSE_DB` | `/data/expense.db` | 〃 | SQLite ファイル（PVC のマウント先） |
| `EXPENSE_STATIC` | `/app/static` | 〃 | イメージ内のフロントエンドの場所 |
| `EXPENSE_SEED` | `false` | `true` | DB が空のときだけテストユーザーとサンプルを投入（理由は「設計上の判断」） |
| `EXPENSE_SECURE_COOKIE` | `false` | `true` | セッション Cookie に `Secure` を付ける |
| `EXPENSE_LOG_FORMAT` | `json` | 〃 | ログの形式。`json` か `text`（未設定なら `text`。「ログ」参照） |

- **`Secure` を明示的に有効にする理由**：TLS は Route（edge）で終端し、Pod には平文 HTTP で届く。アプリからは HTTPS かどうか
  分からないので、設定で伝える。
- **値を変えると Pod が入れ替わる理由**：`envFrom` の環境変数はコンテナ起動時にしか読まれず、ConfigMap を直接編集しても
  動作中の Pod には反映されない。`configMapGenerator` は内容のハッシュを名前に付けるので、値を変えると名前が変わり、
  Deployment の参照（Pod テンプレート）も変わってロールアウトが起きる。
- **`oc edit configmap` で直接変えない。** 名前が変わらないためロールアウトが起きず、git ともずれる。
- 古い ConfigMap は自動では消えない（`oc rollout undo` で戻るときに使われる）。不要になったら
  `oc get configmap -l app.kubernetes.io/name=expense -n <NAMESPACE>` で確認して削除する。
- **機密情報は ConfigMap に入れない。** `EXPENSE_BATCH_TOKEN` は git の外で作る `Secret`（`expense-batch`）から読む。
  値は決してコミットしない（`configMapGenerator` のリテラルは public リポジトリに残る）。

### 確認 1：Secure cookie

ブラウザで Route の URL を開いてログインし、開発者ツール → Application（Firefox は Storage）→ Cookies で
`expense_session` の `Secure` と `HttpOnly` にチェックが付いていることを確認する。コマンドでも確認できる（値は伏せて表示）：
```bash
curl -s -o /dev/null -D - -X POST "$(make -s oc-url)/api/auth/login" \
  -H 'Content-Type: application/json' -d '{"userId":"employee1","password":"Passw0rd!"}' \
  | grep -i '^set-cookie' | sed -E 's/(expense_session=)[^;]+/\1<TOKEN>/'
```

観察結果：Route 経由の HTTPS でログインでき、`expense_session` の `Secure` と `HttpOnly` はどちらも有効だった。

### 確認 2：ConfigMap の変更で Pod が入れ替わる

`EXPENSE_SEED` は DB にデータがあれば影響がないので、これで試す。
```bash
oc get deployment expense -n <NAMESPACE> -o jsonpath='{.spec.template.spec.containers[0].envFrom[0].configMapRef.name}{"\n"}'
oc exec deploy/expense -n <NAMESPACE> -- printenv EXPENSE_SEED   # env 全体は表示しない（EXPENSE_BATCH_TOKEN が出るため）
# deploy/overlays/sandbox/kustomization.yaml の EXPENSE_SEED を false に変える（コミットしない）
make oc-deploy
oc rollout status deployment/expense -n <NAMESPACE>
# 上の 2 つのコマンドを再実行：ConfigMap 名のハッシュが変わり、EXPENSE_SEED=false になっている
git restore deploy/overlays/sandbox/kustomization.yaml && make oc-deploy   # 元に戻す
```
`make oc-deploy` は値を変えなくてもロールアウトを 1 回起こす（「既知の問題」参照）ので、Pod が入れ替わったことだけでは
証拠にならない。ConfigMap 名と Pod 内の環境変数で判断する。

観察結果：

| | Deployment が参照する ConfigMap | Pod 内の `EXPENSE_SEED` |
|---|---|---|
| 変更前 | `expense-config-6gbh4kb725` | `true` |
| 変更後 | `expense-config-kt57ftcbd2` | `false` |

ハッシュは ConfigMap の内容だけで決まるので、適用前に `kubectl kustomize deploy/overlays/sandbox | grep expense-config` で
同じ名前を確認できる。

## リマインドバッチ（CronJob）

CronJob `expense-remind` が平日 9:00（Asia/Tokyo）に `POST /api/admin/batch/reminders` を Service 経由で呼び、
**アプリのプロセスがバッチを実行する**。ジョブの Pod は SQLite にも PVC にも触れない。

### 設計判断：SQLite のデータにどう届くか

PVC `expense-data` は `ReadWriteOnce`（同時に 1 つの**ノード**からだけマウントできる）を要求している。
Sandbox で確認した結果（2026-12）：

| 項目 | 値 |
|---|---|
| PVC | `Bound`、1Gi、アクセスモード `RWO` |
| StorageClass | `gp3`（クラスタのデフォルト）、provisioner `ebs.csi.aws.com`（AWS EBS）、`WaitForFirstConsumer`、`Delete` |
| 他の StorageClass | `gp2`, `gp2-csi`, `gp3-csi`（いずれも EBS）、`efs-sc`（AWS EFS） |

EBS は 1 つのノードに接続するディスクなので、別のノードに置かれたジョブの Pod からはマウントできない。EFS なら複数ノードから
マウントできるが、NFS なので SQLite の WAL は使えず、解決策にならない。

| 案 | 長所 | 短所 |
|---|---|---|
| 1. CronJob が同じ PVC をマウントして `expense remind` を実行 | アプリの変更も Secret も不要 | アプリと同じノードに置く pod affinity が必須。2 つのプロセスが 1 つの SQLite ファイルに書く（同じノードなら SQLite のロックで直列化されるが、WAL はノードをまたげない） |
| **2. CronJob がアプリの HTTP エンドポイントを呼ぶ（採用）** | SQLite を開くのはアプリだけ。ジョブはどのノードでも動く。DB を PostgreSQL 等に変えてもジョブはそのまま | 認証用のトークン（Secret）と小さなコード変更が必要。アプリが停止中だと失敗する |
| 3. `expense serve` の中にスケジューラを持つ | ストレージも認証も問題にならない | スケジュール・履歴・手動実行・失敗の検知を自前で作ることになる。レプリカを増やすと重複実行する |

- **認証**：`Authorization: Bearer <TOKEN>` を Secret `expense-batch` の値と比較する。使えるのはこの POST だけで、他の管理 API には
  使えない。Route からも届くエンドポイントなので、推測できない長さの乱数にする。監査ログの実行者は `system` になる。
- **Secret がない場合**：アプリは起動する（`optional: true`。トークンでの実行だけが無効）。ジョブは
  `CreateContainerConfigError` になり、10 分（`activeDeadlineSeconds`）で失敗する。
- **トークンの変更**：環境変数はコンテナ起動時にしか読まれないので、Secret を作り直した後に
  `oc rollout restart deployment/expense -n <NAMESPACE>` が必要。
- **`concurrencyPolicy: Forbid`**：前回の実行が残っている間は次を始めない。履歴は成功・失敗とも 3 件残す。
- **再試行（`backoffLimit: 3`）**：`Recreate` のロールアウト中はアプリが一時的に止まるため。バッチは 1 トランザクションなので
  途中までの記録は残らないが、完了後に応答だけが失われた場合は再試行でリマインドが重複しうる。
- **Sandbox の 12 時間制限**：Sandbox は、起動から 12 時間たった Pod を（使用中かどうかに関係なく）止め、Deployment を
  0 レプリカにする。CronJob はその間も予定どおりジョブを作るが、呼び先がないので再試行の後 `Failed` になる（アプリは起動しない）。
  `make oc-deploy` か `oc scale deployment/expense --replicas=1 -n <NAMESPACE>` で再開する。失敗した回は後から実行されないが、
  バッチは毎回 7 日以上待っている申請をすべて対象にするので、次に成功した回で拾われる。
- **Service の selector に `app.kubernetes.io/component: web` を加えている理由**：共通ラベルはジョブの Pod にも付くので、
  これがないと Service がジョブの Pod にもトラフィックを送ってしまう。

### 確認：手動で 1 回実行する

```bash
oc create job --from=cronjob/expense-remind remind-manual-1 -n <NAMESPACE>
oc wait --for=condition=complete job/remind-manual-1 --timeout=2m -n <NAMESPACE>
oc logs job/remind-manual-1 -n <NAMESPACE>                          # 結果の JSON（targets, reminders）
oc logs deploy/expense -n <NAMESPACE> | grep 'DUMMY MAIL'           # アプリ側のダミーメール
oc delete job remind-manual-1 -n <NAMESPACE>                        # 後片付け
```
アプリでは `admin1` でログインし、「帳票・バッチ」のリマインド履歴と「監査ログ」（実行者 `system`）で確認できる。

観察結果：手動実行のジョブは完了し、アプリのリマインド履歴と監査ログ（実行者 `system`）の両方に記録された。

## ログ

アプリは `log/slog` で標準出力に 1 行 1 件のログを書く。OpenShift はコンテナの標準出力・標準エラーをそのまま Pod のログとして
扱うので、ファイルやログ用の設定は要らない。クラスタでは JSON（ConfigMap の `EXPENSE_LOG_FORMAT=json`）、ローカルでは
読みやすいテキスト（既定値）になる。

```json
{"time":"2026-12-27T09:05:35.793Z","level":"INFO","msg":"request","method":"POST","path":"/api/auth/login","status":200,"duration_ms":68.781,"user_id":"employee1"}
```

| `msg` | level | 主なフィールド |
|---|---|---|
| `request` | INFO | `method`, `path`, `status`, `duration_ms`（数値、ミリ秒）, `user_id`（認証できたときだけ。バッチは `system`） |
| `reminder batch started` / `finished` | INFO | `run_id`, `user_id`, `threshold` / `targets`, `reminders` |
| `[DUMMY MAIL]` | INFO | `run_id`, `to`, `subject`, `body` |
| `batch token rejected` | WARN | `path`, `configured`（トークンが設定されているか） |
| `reminder batch failed`, `internal error`, `panic`, `fatal` | ERROR | `err` など |

- **出さないもの**：パスワード、セッション Cookie、バッチ用トークン、リクエストの本文・ヘッダ・クエリ文字列。ログインに失敗したときの
  入力 ID も出さない（パスワードを ID 欄に打ち間違えることがあるため）。
- `[DUMMY MAIL]` の本文には申請者名と金額が入る。ログを Issue / PR に貼るときは伏せる。
- **時刻は UTC**（末尾の `Z`）。日本時間は +9 時間。
- 成功した `/api/health` は DEBUG なので出ない（probe が数秒ごとに呼ぶため）。失敗したときは出る。

### コンソールで見る

Workloads → Pods → `expense-...` → **Logs** タブ。検索欄に `/api/auth/login` や `"level":"WARN"` を入れて探す。

### `oc` と `jq` で絞り込む

```bash
oc logs deploy/expense -n <NAMESPACE> | jq -c 'select(.level != "INFO")'                       # 警告とエラー
oc logs deploy/expense -n <NAMESPACE> | jq -c 'select(.path == "/api/auth/login")'             # ログイン
oc logs deploy/expense -n <NAMESPACE> | jq -c 'select(.status >= 400) | {time, path, status}'  # 失敗したリクエスト
oc logs deploy/expense -n <NAMESPACE> | jq -c 'select(.duration_ms > 500)'                     # 遅いリクエスト
```
- JSON でない行が混ざって `jq` が止まるときは `jq -cR 'fromjson? | select(...)'` にする（Go のクラッシュ時のスタックトレースなど）。
- **ログは Pod と一緒に消える。** `oc logs` で見られるのは今の Pod の分だけ（コンテナが再起動した直後は `--previous` で 1 つ前も見られる）。
  残す必要がある操作の記録は、DB の監査ログにある。

観察結果（2026-12）：起動時の `listening` を含めて全行が JSON だった。ログイン（`user_id` と `duration_ms` 付き）と、
わざと間違えたトークンによる `batch token rejected`（WARN）を、`jq` とコンソールの Logs タブの両方で見つけられた。

## データの永続性の確認

アプリで申請を 1 件作成してから：
```bash
oc rollout restart deployment/expense -n <NAMESPACE>
oc rollout status deployment/expense -n <NAMESPACE>
```
再度ログインして、作成した申請が残っていることを確認する。

## Health checks（probe）

3 つの probe はすべて `GET /api/health`（DB を見ずに常に 200 を返す）を叩く。違いは**失敗したときに何が起きるか**。

| probe | 失敗したとき | 設定値（`deploy/base/deployment.yaml`） | 判定までの時間 |
|---|---|---|---|
| `startupProbe` | 成功するまで readiness / liveness を止めておく。上限を超えたらコンテナを再起動 | `periodSeconds: 2`, `timeoutSeconds: 2`, `failureThreshold: 30` | 最大 60 秒待つ |
| `readinessProbe` | Pod を Service の Endpoints から外す（Route は 503）。**再起動はしない** | `periodSeconds: 5`, `timeoutSeconds: 2`, `failureThreshold: 3` | 約 15 秒で外れる |
| `livenessProbe` | コンテナを**再起動する**（繰り返すと `CrashLoopBackOff`） | `periodSeconds: 10`, `timeoutSeconds: 3`, `failureThreshold: 3` | 約 30 秒で再起動 |

値の根拠：

- **起動時間**：`serve` は SQLite のオープンとマイグレーションに加え、DB が空なら初回シード（bcrypt でユーザー 5 人分）を
  終えてから listen を始める。ローカルで約 1 秒。Sandbox では CPU limit 500m、PVC の初回アタッチがあるため数倍かかりうる。
- **`initialDelaySeconds` ではなく `startupProbe` を使う。** 固定の遅延は「遅い初回起動」に合わせると毎回の起動が遅くなり、
  短くすると初回起動中に liveness が失敗して再起動ループになる。startupProbe なら 2 秒間隔で確認して、起動したらすぐ
  readiness / liveness に引き継ぐ。60 秒の上限は実測より十分長くしてある。
- **readiness を liveness より早くする。** 一時的に応答が詰まったときは、まずトラフィックを止める（readiness）だけにして、
  30 秒続いてはじめて再起動する（liveness）。逆にすると、外す前に再起動してしまう。
- **`timeoutSeconds` はデフォルトの 1 秒から 2〜3 秒に延ばす。** CPU limit でスロットリングされたときの誤検知を避けるため。
- レプリカは 1 つなので、readiness が失敗している間は代わりの Pod がなく、アプリ全体が 503 になる。

### 実験：probe をわざと失敗させる

`oc set probe` は Pod テンプレートを書き換えるので、新しい Pod へのロールアウトが起き、新しい Pod で観察することになる。
startupProbe は `/api/health` のままなので通り、その後に readiness / liveness が失敗する。

ターミナルを 2 つ開き、片方で監視しておく：
```bash
oc get pods -l app.kubernetes.io/name=expense -w -n <NAMESPACE>
```

**実験 1（readiness）**
```bash
oc set probe deployment/expense --readiness --get-url=http://:8080/api/nope -n <NAMESPACE>
sleep 30
oc get endpointslice -l kubernetes.io/service-name=expense -n <NAMESPACE> -o jsonpath='{range .items[*].endpoints[*]}{.addresses}{" ready="}{.conditions.ready}{"\n"}{end}'   # readiness 失敗中は ready=false
curl -s -o /dev/null -w '%{http_code}\n' "$(make -s oc-url)/api/health"
oc describe pod -l app.kubernetes.io/name=expense -n <NAMESPACE> | grep -E 'Ready|Restart Count'
oc get events --sort-by=.lastTimestamp -n <NAMESPACE> | grep -E 'Unhealthy|Killing' | tail -5
```
（EndpointSlice は Ready でない Pod のアドレスも `conditions.ready: false` 付きで残すので、`oc get endpointslice` の既定の
ENDPOINTS 列は空になるとは限らない。各エンドポイントの `ready` を見る。旧来の `oc get endpoints` は Ready の Pod だけを
ENDPOINTS 列に出すので空になるが、v1.33 以降は deprecated の警告が出る。）

観察結果：

- `oc get pods -w`：古い Pod が `Terminating` → `Completed` になってから新しい Pod が作られた（`strategy: Recreate`）。
  新しい Pod は `ContainerCreating` に約 11 秒（PVC の付け替え）かかり、その後 `0/1 Running` のまま、**`RESTARTS` は 0**。
- `oc get endpoints expense` の ENDPOINTS 列が空になり（Ready な Pod がない）、Route 経由の `/api/health` は **503**（Router が転送先を持たない）。
- `oc describe pod`：`Ready: False`, `ContainersReady: False`, `Restart Count: 0`。
- イベント：`Warning  Unhealthy  Readiness probe failed: HTTP probe failed with statuscode: 404`。`Killing` は出ない。
- **readiness の失敗は「トラフィックを止める」だけで、コンテナには手を出さない。** なお、この実験では Recreate で
  古い Pod が先に止まるので、503 は「動いていた Pod が 15 秒後に外れた」のではなく「新しい Pod が一度も Ready にならない」ことによる。
- `ContainerCreating` の時間は probe の開始前なので、startupProbe の 60 秒には含まれない。

**実験 2（liveness）**：まず実験 1 を戻してから（下の「戻す」を参照）
```bash
oc set probe deployment/expense --liveness --get-url=http://:8080/api/nope -n <NAMESPACE>
# 数分待って、oc get pods -w で RESTARTS が増えていくのを見る
curl -s -o /dev/null -w '%{http_code}\n' "$(make -s oc-url)/api/health"
oc describe pod -l app.kubernetes.io/name=expense -n <NAMESPACE> | grep -E 'State|Reason|Last State|Ready|Restart Count'
oc get events --sort-by=.lastTimestamp -n <NAMESPACE> | grep -E 'Unhealthy|Killing|BackOff' | tail -8
```

観察結果：

- `oc get pods -w`：コンテナが**約 30 秒ごとに再起動**され、`RESTARTS` が増え続けた。startupProbe は 1〜2 秒で通り、
  その後 liveness が 10 秒間隔で 3 回失敗した時点で kill される（設定どおり）。
- 5 回目の kill の後に `CrashLoopBackOff` になり、次の起動まで約 50 秒待たされた。その後も「起動 → 30 秒後に kill →
  `CrashLoopBackOff`」を繰り返す。
- イベントは 3 段階で出る：
  ```
  Warning  Unhealthy  Liveness probe failed: HTTP probe failed with statuscode: 404
  Normal   Killing    Container expense failed liveness probe, will be restarted
  Warning  BackOff    Back-off restarting failed container expense in pod ...
  ```
- `oc describe pod`（`CrashLoopBackOff` 中）：`State: Waiting / Reason: CrashLoopBackOff`、`Last State: Terminated /
  Reason: Completed`、`Restart Count: 4`。kubelet は SIGTERM で止め、アプリはそれを受けて正常終了するので、
  終了理由は `Error` ではなく `Completed` になる。**終了理由だけ見てもクラッシュとは分からない。イベントの `Killing ... failed liveness probe` を見る。**
- readiness は `/api/health` のままなので、起動している間は Pod が `1/1` に戻り、Route が応答する。
  `CrashLoopBackOff` の待ち時間中は `0/1` で、Route は **503**。実験 1（ずっと 503・再起動なし）との違いはここ。
- **liveness の失敗は「コンテナを再起動する」。** 原因が再起動で直らない場合は再起動ループになるので、
  liveness は readiness より緩く（遅く）しておく。

**戻す**：マニフェストを適用し直すと probe が元に戻る。
```bash
make oc-deploy
oc rollout status deployment/expense -n <NAMESPACE>
```
実験 1・2 のどちらの後も、新しい Pod は実験前と同じ ReplicaSet（同じ Pod テンプレートのハッシュ）から作られた。
つまり Pod テンプレートは実験前とまったく同じに戻っている。実験 2 の後は、再起動 9 回・`CrashLoopBackOff` の Pod が
止まり、新しい Pod が約 12 秒（うち `ContainerCreating` 約 10 秒）で `1/1 Running`・`RESTARTS 0` になった。

Web コンソールでは Topology → expense → Pod を開き、「Events」タブで同じイベントを、「Details」で Ready / 再起動回数を確認できる。

## 30 日リセット後の再デプロイ

Sandbox がリセットされるとリソースもデータも消える。上の「初回デプロイ」の 2〜8 を繰り返す（clone 済みなので 1 は不要）
（新しいトークンでログインし直し、namespace が変わっていれば `local.env` を更新する。Webhook の secret も URL も変わるので、
GitHub 側の古い Webhook は削除して登録し直す）。DB は空から再シードされる。

## 既知の問題・トラブルシューティング

- **ビルドが OOMKilled になる**：`npm ci` と Go のビルドはメモリを使う。`deploy/overlays/sandbox/buildconfig.yaml`
  の `resources.limits.memory` を上げる（namespace のクォータ内で）。クォータは `oc describe quota -n <NAMESPACE>`。
- **ベースイメージの pull が失敗する（Docker Hub のレート制限）**：`node`, `golang`, `alpine` は docker.io から取得する。
  時間をおいて `make oc-build` を再実行する。
- **`make oc-deploy` の再実行でロールアウトが 1 回起きる**：Deployment の `image: expense:latest` が適用し直されるため。
  動作に問題はない。
- **ログ確認**：`oc logs -f bc/expense`（ビルド）、`oc logs deploy/expense`（アプリ）、`oc get events --sort-by=.lastTimestamp`。
- `oc` の出力を Issue / PR に貼るときは、API URL・Route ホスト・namespace を伏せ字にすること。
