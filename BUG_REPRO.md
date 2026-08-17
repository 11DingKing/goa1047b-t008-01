# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

航次延误后做批量改配，等待队列里的预约会被漏掉，麻烦帮我修一下。

场景：win-1 的舱位因为船期延误被冻结，我们把这个窗口等待队列里的货整批改配到下一航次的舱位（下一航次运力充足，完全装得下）。

现象：
1. 返回的 rescheduled 名单比等待队列短。队列里排第二的那条预约根本没被处理：状态还是 queued，还留在 win-1 的等待队列里，也没有被标记成需要人工处理——就像被跳过了一样。
2. 有时同一条预约会在 failed 名单里出现两次，两份计数加起来跟队列长度对不上。
3. 队列越长漏得越多，而且漏掉的总是被处理过的那条后面紧跟着的一条。
4. 队列里只有一条排队预约时完全正常。

复现：给同一个高峰窗口的等待队列放 3 条同目的港的排队预约，下一航次舱位运力给 5（足够全部装下），然后做一次整批改配，对比返回的 rescheduled / failed 名单和队列里剩下的东西。

期望行为：
- 等待队列里每条排队预约都要被处理，且只被处理一次；
- 下一航次装得下的全部改配过去（状态变成 rescheduled、挂到新舱位和新窗口），并从原窗口的等待队列里移除；
- 装不下的进 failed 并被标记为需要人工处理；
- rescheduled 和 failed 两个名单合起来必须正好覆盖全部排队预约，不重复、不遗漏；
- 目的港跟原窗口不一致的货不参与这次改配，保持排队状态留在队列里。

修完请保证 go test -timeout=120s -count=1 ./... 全绿。

## 含 Bug 版本

- 仓库：11DingKing/goa1047b-t008-01
- 仓库地址：https://github.com/11DingKing/goa1047b-t008-01.git
- parent SHA：e30a902789df6763292918328a5189cfb9c78593

## 复现步骤

```bash
git clone -- https://github.com/11DingKing/goa1047b-t008-01.git bug-repro
cd bug-repro
git checkout --detach e30a902789df6763292918328a5189cfb9c78593
go test -timeout=120s ./internal/service/ -run "TestRescheduleFromWaitlist_MovesEveryQueuedReservation|TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued|TestRescheduleFromWaitlist_FlagsOverflowForManualHandling" -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s ./internal/service/ -run "TestRescheduleFromWaitlist_MovesEveryQueuedReservation|TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued|TestRescheduleFromWaitlist_FlagsOverflowForManualHandling" -count=1 -v
=== RUN   TestRescheduleFromWaitlist_MovesEveryQueuedReservation
    waitlist_reschedule_test.go:84: reservation req-b rescheduled 0 time(s), want exactly 1; rescheduled=[req-a req-c]
--- FAIL: TestRescheduleFromWaitlist_MovesEveryQueuedReservation (0.00s)
=== RUN   TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued
--- PASS: TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued (0.00s)
=== RUN   TestRescheduleFromWaitlist_FlagsOverflowForManualHandling
    waitlist_reschedule_test.go:190: reservation req-b reported 0 time(s), want exactly 1; rescheduled=[req-a req-c] failed=[req-d req-d]
--- FAIL: TestRescheduleFromWaitlist_FlagsOverflowForManualHandling (0.00s)
FAIL
FAIL	github.com/arctic-express/scheduler/internal/service	0.028s
FAIL

```

stderr：

```text
(empty)
```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test -timeout=120s ./internal/service/ -run "TestRescheduleFromWaitlist_MovesEveryQueuedReservation|TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued|TestRescheduleFromWaitlist_FlagsOverflowForManualHandling" -count=1 -v
=== RUN   TestRescheduleFromWaitlist_MovesEveryQueuedReservation
    waitlist_reschedule_test.go:84: reservation req-b rescheduled 0 time(s), want exactly 1; rescheduled=[req-a req-c]
--- FAIL: TestRescheduleFromWaitlist_MovesEveryQueuedReservation (0.00s)
=== RUN   TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued
--- PASS: TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued (0.00s)
=== RUN   TestRescheduleFromWaitlist_FlagsOverflowForManualHandling
    waitlist_reschedule_test.go:190: reservation req-b reported 0 time(s), want exactly 1; rescheduled=[req-a req-c] failed=[req-d req-d]
--- FAIL: TestRescheduleFromWaitlist_FlagsOverflowForManualHandling (0.00s)
FAIL
FAIL	github.com/arctic-express/scheduler/internal/service	0.002s
FAIL

```

stderr：

```text
(empty)
```

## 通过条件

通过标准（bugfix）：
1. 定向复现命令在修复后全部通过：
   go test -timeout=120s ./internal/service/ -run 'TestRescheduleFromWaitlist_MovesEveryQueuedReservation|TestRescheduleFromWaitlist_SkipsOtherDestinationsAndKeepsThemQueued|TestRescheduleFromWaitlist_FlagsOverflowForManualHandling' -count=1 -v
2. 全量回归通过：go test -timeout=120s -count=1 ./...（本仓库全量可跑，未做范围收敛）
3. go build ./... 与 go vet ./... 均为 exit 0
4. linux/amd64 与 linux/arm64 两个架构下上述命令均通过
5. 断言的是公开行为：批量改配返回的 rescheduled / failed 名单内容与计数、每条预约的状态与所属舱位/窗口、人工处理标记，以及原窗口等待队列的剩余内容；断言的是完整名单而不只是长度
6. 不得通过修改或跳过测试、放宽断言使结果变绿
