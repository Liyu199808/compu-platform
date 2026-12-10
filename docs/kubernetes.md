# Kubernetes 设计

> 对应 `docs/DESIGN.md` §10。本文只做设计，不改变现有代码与契约：当前实现仍是
> SQLite + 进程内调度器；本文说明同一套任务语义如何落到真实 Kubernetes 上，
> 并给出一个可通过 `kubectl apply --dry-run=client -f` 的 4 卡 Job 示例。
> 失败回写所需的契约扩展已由独立 PR #13（`Transition.FailReason` + `FailSystem`）
> 先行完成。
>
> 结论先行：**平台任务 = `batch/v1 Job`，一个任务一个 Pod，整卡申请，节点由平台
> 调度器选定并钉死；真实状态以 Job/Pod 的 informer 事件为准，写回仍走
> `ApplyTransition` 的 CAS，因此四态与"资源占用由 RUNNING 聚合派生"这两条不变量不变。**

## 0. 与 DESIGN §10 的对应关系

| DESIGN §10 要点 | 本文位置 |
|---|---|
| 1. 任务 → Job，常驻服务才用 Deployment | §1 |
| 2. GPU 声明与 device-plugin | §2 |
| 3. Pending 排查 | §3 |
| 4. 真实状态（informer） | §4 |
| 5. 平台调度器与 kube-scheduler 分工 | §5 |
| 6. 多用户 Namespace + ResourceQuota（扩展） | §6 |
| 7. `K8sExecutor` 迁移路径 | §7 |
| 附：4 卡 Job YAML | §8 |

## 1. 任务 → Job

### 1.1 为什么是 Job

平台执行的是**批任务**（DESIGN §1.1）：有明确的完成信号，完成/取消后释放
GPU。K8s 中对应的抽象是 `batch/v1 Job`：

- **Job**：run-to-completion，Pod 退出即结束，`status.succeeded` 就是"完成"；
- **Deployment**：只用于常驻服务（API、SSE、前端），本平台的任务不是常驻服务；
- **裸 Pod**：没有完成/重试语义，也缺少 Job 的控制器与 TTL 回收，不选。

一个任务一个 Pod，**不跨 Pod 拆分**——这与"每个 GPU 任务只能落在一台节点上"
（DESIGN §1.1、§5.1）是同一约束：一个 Pod 的 `nvidia.com/gpu` 只能由同一节点
提供，天然保证不跨节点。

### 1.2 字段映射

| 平台字段（`internal/domain/types.go`） | K8s 位置 | 说明 |
|---|---|---|
| `Task.ID`（UUID） | Job 名为 `task-` 加任务 UUID，标签 `platform/task-id` | UUID 本身是合法的 DNS-1123 名称，可直接拼进 Job 名 |
| `Task.OwnerID` | 标签 `platform/user-id`、annotation `platform/username` | 标签只放 ID；用户名是自由文本，可能含中文/大写，只能放 annotation |
| `Task.GPUCount` | `resources.limits["nvidia.com/gpu"]` | 整数卡，见 §2 |
| `Task.DurationSec`（1–86400） | `activeDeadlineSeconds` | 不填 → 不设该字段，任务一直运行到自行退出或手动完成 |
| `Task.NodeName` | `nodeSelector["kubernetes.io/hostname"]` | 平台调度器已做 Best-Fit，见 §5 |
| `Task.StartedAt` | 在 `QUEUED → RUNNING` 的 CAS 中写入；`Job.status.startTime` 用于对账校验 | 状态转移契约只允许在转移时写 `started_at`，不单独回写 |
| `Task.FailReason` | Job/Pod 的 condition/terminated reason | 见 §4.3 |
| `Task.Status` | Job/Pod 状态派生 | 四态不变，见 §4 |

其他固定字段与理由：

| 字段 | 取值 | 理由 |
|---|---|---|
| `completions` / `parallelism` | 均为 `1` | 一个任务只跑一个 Pod；多 worker 由任务内部自己起进程（如 `torchrun`），平台不负责拓扑 |
| `restartPolicy` | `Never` | 容器退出即结束；失败由平台语义处理，不在 Pod 内重启 |
| `backoffLimit` | `0` | 失败不自动重跑：GPU 任务是计费/占卡资源，自动重试会重复占卡，且可能无限循环；重试应由用户重新提交 |
| `ttlSecondsAfterFinished` | `600` | 给 informer 留出观察终态并回写的时间，之后由 TTL 控制器回收 Job 对象 |
| `activeDeadlineSeconds` | `duration_sec` | 由 kubelet 强制终止，对应平台的 `max_runtime` 语义 |

### 1.3 名称、标签与 annotation

- Job 名：`task-3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f`（`task-` + UUID），
  幂等创建时同名 Job 必然落到同一个对象上。
- 标签（可用于 selector，必须是合法 label 值）：
  - `app.kubernetes.io/name: compu-platform-task`
  - `platform/task-id: 3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f`
  - `platform/user-id: 8d4e2a10-6c7b-4f3e-a1d2-5b9c8e7f6a50`
- annotation（自由文本）：`platform/task-name`、`platform/username`、
  `platform/submitted-at`。任务名与用户名可能含中文或大写字母，不能做 label 值。

## 2. GPU 声明

### 2.1 只写 limits

```yaml
resources:
  limits:
    nvidia.com/gpu: "4"
```

- `nvidia.com/gpu` 是**扩展资源**：只能出现在 `limits` 中；不写 `requests`
  时，Kubernetes 会自动把 requests 设为与 limits 相同（准入时默认化）。
  显式写 `requests` 也不会错，但没必要，且容易与 limits 不一致。
- 值是字符串整数。不支持 `0.5` 这类小数卡：当前设计只做整卡。
- 不写 GPU 的容器拿不到 GPU；写了 N 卡的 Pod 必须在一台至少有 N 张空闲卡的
  节点上，这与平台"候选节点 = `free_gpus >= gpu_count`"一一对应。

### 2.2 前置条件

1. 节点已安装 **NVIDIA 驱动**；
2. 集群已部署 **NVIDIA device-plugin**（或 GPU Operator），且 DaemonSet 在目标
   节点上 Ready；
3. 节点 `Allocatable` 中出现 `nvidia.com/gpu`，数量等于物理卡数。

检查：

```bash
kubectl get nodes -o custom-columns='NAME:.metadata.name,GPU:.status.allocatable.nvidia\.com/gpu'
kubectl get pods -n kube-system -l name=nvidia-device-plugin-ds -o wide
kubectl describe node node-a | sed -n '/Allocatable/,/Events/p'
```

平台的 `GPU_NODES`（默认 `node-a:4,node-b:2`，见 `internal/config/config.go`）
必须与真实 `Allocatable` 一致。真实部署时应改为从 Node 对象读取容量，否则会
出现"平台认为有空闲卡、K8s 却调度不上"的假空闲。

### 2.3 不支持小数卡

MIG、时间片、GPU 共享都不在本设计内：

- 整卡申请让"空闲量 = 总卡数 − RUNNING 卡数"的账本简单且可证明；
- 若未来要支持，需要在节点侧开启 MIG 并把 `nvidia.com/mig-1g.5gb` 之类资源
  纳入平台节点模型，属于独立的容量模型改动。

## 3. Pending 排查

Pod 处于 `Pending` 表示**尚未绑定到节点或容器尚未启动**。按下面的顺序排查，
每一步都对应一类常见原因。

```bash
# 1. 找到任务对应的 Pod（标签由 Job 模板带下来）
kubectl get pods -A -l platform/task-id=3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f -o wide

# 2. 看 Pod Events（最关键）
kubectl describe pod -n platform -l platform/task-id=3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f

# 3. 看节点 Allocatable / Allocated
kubectl describe node node-a | sed -n '/Allocatable/,/Events/p'

# 4. 集群最近事件，按时间排序
kubectl get events -n platform --sort-by=.lastTimestamp | tail -30
```

| Events 中的症状 | 根因 | 下一步 |
|---|---|---|
| `0/2 nodes are available: 2 Insufficient nvidia.com/gpu` | 节点 GPU 已被其他 Pod 占用，或请求数超过单节点容量 | `kubectl describe node node-a` 看 `Allocated resources`；确认平台账本与真实占用一致 |
| `no nodes available to schedule pods` 且节点 GPU 显示 `0` | device-plugin 未就绪或驱动异常 | 查 `kube-system` 下 device-plugin DaemonSet 的 Pod 日志与节点状态 |
| `node(s) had untolerated taint` | 节点有 taint（如 `nvidia.com/gpu=present:NoSchedule`），Pod 没有 toleration | 在 Job 模板中加对应 `tolerations`，或由 GPU Operator 统一注入 |
| `node(s) didn't match Pod's node affinity/selector` | 平台钉死的 `node-a` 与实际节点名不一致，或标签缺失 | 核对节点名与 `kubernetes.io/hostname` 标签 |
| `exceeded quota: user-gpu-quota` | 用户 Namespace 的 `ResourceQuota` 用满 | `kubectl describe quota -n platform-user-8d4e2a10`，见 §6 |
| `ImagePullBackOff` / `ErrImagePull` | 镜像名错误、私有仓库未授权、网络不通 | 检查 image 与 `imagePullSecrets`；`kubectl describe pod` 的 Events 会给出具体错误 |
| `pod has unbound immediate PersistentVolumeClaims` | 任务声明了 PVC，但存储未就绪 | 查 PVC/PV 绑定状态与 StorageClass |
| `0/2 nodes are available: 1 node(s) had volume node affinity conflict` | PVC 与钉死节点不在同一可用区 | 调整节点选择或存储拓扑 |

规则：**先看 Pod Events，再看 Node 容量，最后看集群事件**。大多数 Pending
在 `describe pod` 的 Events 里已经写明了原因。

## 4. 真实状态回写

### 4.1 为什么用 informer，而不是轮询 Job

平台不需要自己猜任务的真实状态：Job/Pod 的状态就是事实来源。使用 client-go
的 SharedInformer list-watch：

- 启动时先 `List` 全量，之后 `Watch` 增量；连接断开自动重连并重新 List；
- 事件按对象 key 进入 workqueue，同一任务的多条事件会被合并；
- 回调只负责"把最新状态映射成一次 CAS 写回"，不直接改数据库。

需要 watch 两类对象：

| 对象 | 用途 |
|---|---|
| `batch/v1 Job`（label selector 匹配 `platform/task-id` 存在） | 终态：`Complete` / `Failed`，以及终态原因 |
| `core/v1 Pod`（同一 selector） | 细分阶段：`Pending` / `Running`，以及容器终止原因（OOMKilled 等） |

label selector 使用 requirement `platform/task-id Exists`，这样只接收平台创建
的对象，不与其他工作负载混在一起。

### 4.2 状态映射

平台的持久状态仍然只有四个（`internal/domain/types.go`）：
`QUEUED` / `RUNNING` / `COMPLETED` / `CANCELED`。K8s 观测到的是**细分阶段**，
"调度中"只是 UI 派生展示，不是第五个状态。

| K8s 观测 | 平台状态 | 说明 |
|---|---|---|
| Job 尚未创建 | `QUEUED` | 任务在平台队列里，尚未通过准入 |
| Pod `Pending` | `RUNNING` | 平台已在准入时预占 GPU（见 §4.4）；UI 可派生显示"调度中" |
| Pod `Running` | `RUNNING` | 容器已启动，任务真正在算 |
| Job `Complete`（`status.succeeded=1`） | `COMPLETED` | 正常结束 |
| Job `Failed`，reason `DeadlineExceeded` | `COMPLETED`，`fail_reason=DeadlineExceeded` | `activeDeadlineSeconds` 到期，对应平台超时 |
| Job `Failed`，reason `BackoffLimitExceeded` | `COMPLETED`，`fail_reason=BackoffLimitExceeded` | 本设计 `backoffLimit=0`，容器失败一次即终态 |
| Pod `Failed` 且容器 `OOMKilled` | `COMPLETED`，`fail_reason=OOMKilled` | 显存不足 |
| Pod `Failed` 且 `status.reason=NodeLost` | `COMPLETED`，`fail_reason=NodeLost` | 节点失联；`backoffLimit=0` 下 Job 也会以 Failed 收场，不自动重试 |
| Pod `Failed` 且 `status.reason=Evicted` | `COMPLETED`，`fail_reason=Evicted` | 节点压力驱逐 |
| Job 丢失（DB 仍 RUNNING） | 宽限期内补建；超期仍未建立则 `COMPLETED`，`fail_reason=JobMissing` | 见 §4.5 对账 |

> 为什么 Pending 也记为 RUNNING：GPU 是一旦准入就必须**预占**的资源。
> 如果等 Pod 真正 Running 才占用，Pending 期间同一批 GPU 会被平台再次分配，
> 就会出现真实超卖。预占发生在 `QUEUED → RUNNING` 的 CAS 里，和现在的调度器
> 完全一致；Pod Pending 只是"已占卡、等 kube-scheduler 绑定"的中间态。

### 4.3 失败原因

`fail_reason` 存英文机器可读值，直接来自 K8s 的 reason：

```
DeadlineExceeded | BackoffLimitExceeded | OOMKilled | NodeLost | Evicted |
ImagePullBackOff | ErrImagePull | CreateContainerError | JobMissing | JobCreateFailed
```

UI 负责把这些值翻译成中文。平台不解析容器日志来判断失败原因——日志是用户的，
不是状态机的一部分。

### 4.4 写回必须走 CAS

informer 的事件可能重复、乱序，重启后还会重放（初始 List 会把所有现存对象
当作 Add 事件再来一遍）。因此写回只有一种正确做法：

1. 从 Job/Pod 计算目标状态与 `fail_reason`；
2. 构造 `domain.Transition{From: RUNNING, To: COMPLETED, FailReason: ...}`（失败
   路径写原因，契约见 §7.2 与 PR #13）；
3. 调用 `ApplyTransition` 的 CAS。

- CAS 失败（`RowsAffected=0`）：任务已经被别的路径改成终态（用户手动完成、
  取消、另一条 informer 事件），本次写回直接丢弃，**不重复写事件、不重复通知**；
- CAS 成功：状态与 `task_events` 在同一事务内提交，后续通知沿用现有的
  `notifyingStore` 装饰链，恰好一次。

这与 DESIGN §4.2、§6.1 是同一套机制：K8s 只替换"谁触发完成"，不替换"如何
原子地完成"。

### 4.5 重启与对账

进程重启后，先 List 全量对象，再对账：

| DB 状态 | K8s 实际 | 动作 |
|---|---|---|
| `RUNNING` | Job 存在 | 无操作；等待 informer 事件 |
| `RUNNING` | Job 不存在（崩溃窗口或被外部删除） | 用同一任务 UUID 对应的 Job 名**补建 Job**（创建幂等）；超过宽限期仍无法补建 → CAS 为 `COMPLETED`，`fail_reason=JobMissing` |
| `QUEUED` | 不存在 | 无操作；启动后调用一次平台 `RunOnce()`（DESIGN §6.4） |
| `COMPLETED` / `CANCELED` | Job 仍存在 | 删除 Job（孤儿回收） |
| DB 无此任务 | Job 带平台标签 | 删除 Job，并记录告警；说明有人绕过平台创建了对象 |

对账以 DB 的状态机为唯一裁决者，K8s 是观测源。这样即使 informer 丢事件、
进程在任意时刻崩溃，重启后也能收敛。

## 5. 平台调度器与 kube-scheduler 的分工

### 5.1 两个调度器，各管一段

| 能力 | 平台调度器（本仓库 `internal/scheduler`） | kube-scheduler |
|---|---|---|
| 准入与排队 | ✅ FIFO + 队头预留（队头放不下时后队可利用永远放不下队头的节点） | ❌ |
| 配额 / 优先级 | ✅ 扩展点（DESIGN §5.4） | 有限（PriorityClass、ResourceQuota 在准入层） |
| 整节点装箱 | ✅ Best-Fit，按整卡选节点 | ❌ 不感知任务队列 |
| 节点绑定 | ❌ 只写出 `node_name` | ✅ 真正的 bind |
| 抢占 / 驱逐 | ❌ | ✅ |

一句话：**平台调度器决定"去哪个节点"，kube-scheduler 决定"在这台节点上什么时候
能起来"**。前者是业务调度，后者是集群放置。

### 5.2 必须钉死节点

平台做完 Best-Fit 后，Job 模板用 `nodeSelector` 钉死节点：

```yaml
nodeSelector:
  kubernetes.io/hostname: node-a
```

如果不钉节点，kube-scheduler 会按自己的打分重新选一台，可能与平台的 Best-Fit
不一致：平台账本算在 `node-b`，Pod 却跑到了 `node-a`，两边容量账本立刻分叉，
严重时出现同一张卡被两个任务同时使用。钉死节点后，kube-scheduler 只剩"在
`node-a` 上检查 taint/toleration、资源是否够"这一件事。

### 5.3 生产可用 Volcano / Kueue

平台调度器本质上是在做**队列与 gang 放置**。生产环境不建议自己实现完整的
队列体系，可以换成：

- **Volcano**：`PodGroup` + gang scheduling，适合多卡任务的"要么全给、要么等"；
- **Kueue**：`ClusterQueue` / `LocalQueue` 做配额与排队，Job 经准入后由
  kube-scheduler 绑定。

迁移后平台侧的 FIFO/Best-Fit 可以退化成"向队列提交 + 查询队列状态"，或者直接
由 Kueue 的队列策略表达。本文保留自研调度器的描述，是为了与当前代码一一对应。

## 6. 多用户映射（扩展，不在本次实现）

当前只有一个平台数据库做归属隔离；如果要在 K8s 层也隔离，推荐：

1. **每用户一个 Namespace**：`platform-user-8d4e2a10`（用户 UUID 前 8 位，
   保证合法且可读）；
2. **ResourceQuota** 限制该用户的 GPU 与 Pod 总数：

   ```yaml
   apiVersion: v1
   kind: ResourceQuota
   metadata:
     name: user-gpu-quota
     namespace: platform-user-8d4e2a10
   spec:
     hard:
       limits.nvidia.com/gpu: "4"
       pods: "10"
   ```

   扩展资源在配额里用 `limits.nvidia.com/gpu` 这种键表达；`pods` 防止用户用大量 1 卡任务
   占满调度器；
3. **LimitRange** 给容器设置默认 GPU/CPU 上限，防止忘写 limits；
4. **RBAC**：平台控制面用 ClusterRole 创建 Job；用户命名空间只给只读或
   不允许直接访问；
5. 任务标签保留 `platform/user-id`，跨 Namespace 仍可按用户聚合查询。

配额检查仍应在**平台准入层**做（`users` 表增加配额字段，DESIGN §5.4 的扩展
点）：ResourceQuota 是第二道保险，负责兜住绕过平台的直接提交；平台层负责给
用户可读的"配额已满"错误，而不是让用户自己去看 K8s Events。

成本：每用户多一个 Namespace、Quota、LimitRange、RBAC 绑定，用户量大时需要
命名空间生命周期管理（删除用户时清理）。本项目不实现，只把它写成扩展点。

## 7. `K8sExecutor` 迁移路径

### 7.1 不变的部分

- `domain.Task`、四态与 `ApplyTransition` 的单一写原语不变；`Transition` 仅在
  PR #13 中增加了可选的 `FailReason`（失败回写用）；
- 四态状态机与"资源占用由 RUNNING 聚合派生"不变；
- 平台调度器的准入逻辑不变（仍是 FIFO + Best-Fit）；
- SSE、通知、任务 API 不变：它们只消费状态变化，不关心状态由谁触发。

变的只有两件事：**谁创建真实工作负载**、**谁观测真实状态**。

### 7.2 新增 `K8sExecutor`

```go
// 未来包：internal/executor/k8s
type K8sExecutor struct {
    client   kubernetes.Interface
    factory  informers.SharedInformerFactory
    queue    workqueue.TypedRateLimitingInterface[string]
    store    Store // 复用 §2.4 的窄接口
}

func (e *K8sExecutor) Start(ctx context.Context, task domain.Task) error
func (e *K8sExecutor) Stop(ctx context.Context, taskID string) error
func (e *K8sExecutor) Run(ctx context.Context)   // 启动 informer 与 worker
```

- `Start()`：按 §1.2 生成 Job 并 `Create`；`AlreadyExists` 视为成功（幂等）；
- `Stop()`：`Delete` Job，传播策略 `Background`；`NotFound` 视为成功；
- `Run()`：SharedInformer 监听 Job/Pod，事件入 workqueue，worker 调
  `reconcileTask()`，最终只做一次 `ApplyTransition`。

`K8sExecutor` 不直接写 `tasks` 表，也不发通知；它只调用 service 暴露的
`CompleteSystem` / `FailSystem`（后者是新方法，内部仍然是 `ApplyTransition`），
保持与现有 executor 相同的"执行器不写库"边界。

> **契约已扩展（PR #13 已合并）**：`domain.Transition` 新增可选
> `FailReason *string`，`ApplyTransition` 用 `COALESCE(?, fail_reason)` 写入，
> `nil` 保留原值；`TaskService.FailSystem` 只把 `RUNNING` 转为 `COMPLETED`
> 并写原因，成功后重新调度释放 GPU。K8s 的 `Failed` 回写直接调用
> `FailSystem(reason)` 即可，不再需要绕过唯一写原语。

### 7.3 创建 Job 与 CAS 的顺序

推荐 **先 CAS、后创建 Job**：

```
QUEUED --CAS--> RUNNING(node_name, started_at) --Create Job--> Pod
```

理由：

- 平台账本以 RUNNING 为唯一占用依据。先把 `QUEUED → RUNNING` 的 CAS 做掉，
  才能保证这张卡不会被下一次 `RunOnce()` 再分配；
- 反过来"先建 Job、后 CAS"会留下一个窗口：Job 已经占了真实 GPU，但 DB 还是
  `QUEUED`，下一次调度完全可能把同一张卡再分给别的任务，造成**真实超卖**；
- 先 CAS 的代价是"RUNNING 但 Job 尚未创建"的崩溃窗口。这个窗口由 §4.5 的
  对账补建 Job，创建本身就是幂等的（同名 `AlreadyExists` 即成功）；
- 创建 Job 返回不可恢复错误（如 RBAC 拒绝、节点标签已不存在）时，立即
  `RUNNING → COMPLETED`，`fail_reason=JobCreateFailed`，释放 GPU 并触发下一轮
  调度，不让队列卡死。

### 7.4 完成、取消与超时

| 路径 | 动作 |
|---|---|
| 任务自然结束 | Job `Complete` → informer → `CompleteSystem` → CAS 到 `COMPLETED` |
| 任务失败 | Job `Failed` → informer 取 reason → `FailSystem` → CAS 到 `COMPLETED`，写 `fail_reason` |
| 用户手动完成 | API 走现有 `Complete`：CAS 到 `COMPLETED`，随后 `Stop()` 删除 Job；删除失败由对账重试 |
| 用户取消 | API 走现有 `Cancel`：CAS 到 `CANCELED`，随后 `Stop()` 删除 Job |
| 超时 | `duration_sec` → `activeDeadlineSeconds`，kubelet 终止 Pod，Job 以 `DeadlineExceeded` 失败；informer 写 `fail_reason` |

说明：手动完成/取消是"先 CAS、后删除"。这样 API 保持同步语义（立即返回终态
任务），但删除是异步的，Pod 真正退出前可能还有极短的真实资源重叠。生产环境
若要求严格到"Pod 消失才算释放"，可以改为 `Stop()` 后等待 Pod 终止，再由
informer 回写终态；代价是完成/取消接口变成异步（202）。本设计选择保持现有
API 契约，把严格性交给 Kueue/Volcano 或 finalizer 处理。

### 7.5 需要的最小权限

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: compu-platform-executor
rules:
  - apiGroups: ["batch"]
    resources: ["jobs"]
    verbs: ["get", "list", "watch", "create", "delete"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list", "watch"]
  - apiGroups: [""]
    resources: ["events"]
    verbs: ["get", "list", "watch"]
```

### 7.6 测试建议

`K8sExecutor` 的映射逻辑（Job/Pod → 目标状态）应该是一个纯函数，用表驱动
测试覆盖 §4.2 的每一行；informer 与 workqueue 用 `k8s.io/client-go` 的 fake
clientset 驱动，不需要真实集群。这是迁移前就应该先写的测试，避免"设计对、
实现错"。

## 8. 4 卡 Job 示例

下面是一个 4 卡任务的完整 Job。假设平台已按 Best-Fit 把它分配到 `node-a`，
`duration_sec=3600`，任务与用户 ID 使用固定示例值。镜像与命令只是示例：
真实提交中它们来自任务参数，平台只负责注入资源、标签与节点约束。

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: task-3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f
  namespace: platform
  labels:
    app.kubernetes.io/name: compu-platform-task
    platform/task-id: 3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f
    platform/user-id: 8d4e2a10-6c7b-4f3e-a1d2-5b9c8e7f6a50
  annotations:
    platform/task-name: resnet50-4gpu-demo
    platform/submitted-at: "2026-12-07T10:00:00Z"
spec:
  completions: 1
  parallelism: 1
  backoffLimit: 0
  activeDeadlineSeconds: 3600
  ttlSecondsAfterFinished: 600
  template:
    metadata:
      labels:
        app.kubernetes.io/name: compu-platform-task
        platform/task-id: 3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f
        platform/user-id: 8d4e2a10-6c7b-4f3e-a1d2-5b9c8e7f6a50
    spec:
      restartPolicy: Never
      nodeSelector:
        kubernetes.io/hostname: node-a
      containers:
        - name: trainer
          image: nvidia/cuda:12.4.1-base-ubuntu22.04
          command:
            - bash
            - -c
            - |
              nvidia-smi -L
              sleep 1800
          resources:
            limits:
              nvidia.com/gpu: "4"
```

逐项说明：

- `name` / `platform/task-id` 同为任务 UUID：创建幂等，也方便 informer 反查；
- `namespace: platform`：平台任务所在命名空间；多用户模式下换成每用户
  Namespace（§6）；
- `nodeSelector` 钉死 `node-a`：平台 Best-Fit 的结果，kube-scheduler 不再改选；
- `limits.nvidia.com/gpu: "4"`：只写 limits，requests 由准入自动补齐；
- `backoffLimit: 0` + `restartPolicy: Never`：失败一次即终态，不自动重跑；
- `activeDeadlineSeconds: 3600`：对应 `duration_sec=3600`；
- `ttlSecondsAfterFinished: 600`：给 informer 留 10 分钟观察终态；
- 示例命令 `nvidia-smi -L` + `sleep 1800` 让 Pod 持续占用 4 张卡约 30 分钟，
  便于在真实集群上观察调度与回收；真实任务替换为训练入口即可。

## 9. 校验

在任意可访问 API Server 的环境里执行下面的命令（只需要 discovery，不会创建
对象）：

```bash
tmp=$(mktemp -d)
# 只取 §8 的 Job 段，避免把 §6 的 ResourceQuota 示例拼进同一个文件
sed -n '/^## 8\. 4 卡 Job 示例/,/^## 9\. 校验/p' docs/kubernetes.md \
  | awk '/^```yaml$/{f=1;next} /^```$/{f=0} f' > "$tmp/job.yaml"
kubectl apply --dry-run=client -f "$tmp/job.yaml"
```

预期输出（名称与内容可能因 kubectl 版本略有差异）：

```
job.batch/task-3f2c9a7e-5b1d-4c8a-9e6f-0a1b2c3d4e5f created (dry run)
```

**没有集群时要注意**：`apply` 即使加了 `--dry-run=client`，也必须先向 API
Server 做一次 discovery（确定 `batch/v1` 的 Job 资源映射）。没有可用 kubeconfig
时，kubectl 1.31 会报 `failed to download openapi`；再加 `--validate=false`
会跳过 OpenAPI 字段校验，但随后仍会因 discovery 失败报
`couldn't get current server API group list`。也就是说，**不存在"完全没有 API
Server 也能跑 `kubectl apply --dry-run=client -f`"的办法**。三种可选做法：

1. 指向任意一个开发集群（kind / minikube / k3s 都行），命令保持原样；
2. 用官方容器并接入同一个 API Server 网络：

   ```bash
   docker run --rm --network kind \
     -v "$tmp:/work:ro" -w /work -e KUBECONFIG=/work/kubeconfig \
     registry.k8s.io/kubectl:v1.31.0 apply --dry-run=client -f job.yaml
   ```

   上例假设 API Server 在 kind 默认的 Docker 网络 `kind` 中；用其他集群时换成对应
   网络。kubeconfig 里的 `server` 要写容器内可达的地址（如
   `https://kind-control-plane:6443`），不能直接用宿主机的 `127.0.0.1`。

3. 完全离线时改用 `kubeconform -strict` 之类基于 JSON Schema 的校验器（校验
   字段结构，不替代真实集群的准入与调度）。

`--dry-run=client` 不创建对象、不触发准入与调度，也不能替代 device-plugin 与
真实容量的检查；但它证明了 YAML 的语法、字段与资源映射正确。

## 10. 明确不做

| 项 | 原因 |
|---|---|
| 真实集群部署与 GPU 驱动安装 | 当前范围不要求；本文只给设计与可校验的 YAML |
| 多副本调度器 | 见 DESIGN §6.3；需要租约或外部队列，不在本次范围 |
| 每用户 GPU 配额落地 | 只写扩展点（§6、DESIGN §5.4），不改 `users` 表 |
| 小数卡 / MIG / 时间片 | 整卡模型更简单，且与现有账本一致 |
| Job 自动重试 | 会重复占卡；重试由用户重新提交 |
| Volcano/Kueue 实际接入 | 生产建议，本文只说明分工与迁移方向 |
| 自研 Operator / CRD | 现有 `Executor` 抽象 + informer 足够，不引入 CRD |
| 修改 `domain.Transition` / `ApplyTransition` 契约 | 已由独立 PR #13 完成加法式扩展（`Transition.FailReason`）；本文不再重复修改 |
