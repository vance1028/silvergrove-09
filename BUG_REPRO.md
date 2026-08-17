# Bug Reproduction

## 包的性质

当前 test_model_fix 保存的是被测模型修复后的结果源码，不是初始含 Bug 源码。要复现原始缺陷，必须检出下面固定的 parent SHA；不要在当前修复结果源码上期待重新出现修复前失败。生成系统使用的可信验证补丁和完整验证日志仅在本地留存，不提交到结果分支。

## 问题现象

订舱因确认超时被改配到下一航次后，原订舱的 frozen_quota 立即变成 0；此时后继订舱尚未确认，按规则原订舱应继续保留箱量，直到后继确认后才释放。请调查并给出准确根因和实际证据，先不要修改代码。

## 含 Bug 版本

- 仓库：vance1028/silvergrove-09
- 仓库地址：https://github.com/vance1028/silvergrove-09.git
- parent SHA：e359741368428bd913653068e79708a0ba3979bc

## 复现步骤

```bash
git clone -- https://github.com/vance1028/silvergrove-09.git bug-repro
cd bug-repro
git checkout --detach e359741368428bd913653068e79708a0ba3979bc
go test ./internal/service -run TestConfirmTimeoutTriggersReassign -count=1 -v
```

## 双架构完整错误信息

### linux/amd64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/service -run TestConfirmTimeoutTriggersReassign -count=1 -v
=== RUN   TestConfirmTimeoutTriggersReassign
    service_test.go:146: frozen quota = 0, want 1
--- FAIL: TestConfirmTimeoutTriggersReassign (0.00s)
FAIL
FAIL	github.com/haijie/shipping-dispatch/internal/service	0.001s
FAIL

```

stderr：

```text
warning: internal/service/service_test.go has type 100755, expected 100644
warning: internal/service/service_test.go has type 100755, expected 100644

```

### linux/arm64

- 容器内复现预期退出码：1
- 容器内复现实际退出码：1

stdout：

```text
$ go test ./internal/service -run TestConfirmTimeoutTriggersReassign -count=1 -v
=== RUN   TestConfirmTimeoutTriggersReassign
    service_test.go:146: frozen quota = 0, want 1
--- FAIL: TestConfirmTimeoutTriggersReassign (0.01s)
FAIL
FAIL	github.com/haijie/shipping-dispatch/internal/service	0.092s
FAIL

```

stderr：

```text
warning: internal/service/service_test.go has type 100755, expected 100644
warning: internal/service/service_test.go has type 100755, expected 100644

```

## 通过条件

准确定位改配后冻结箱量过早清零的 Go 文件、具体符号和完整状态持久化因果机制，并用定向复现证据支持；调查结束时目标仓库保持零改动。
