// Both PID 1 and the single pods/exec command enter this binary directly.
// The filter denies creation of IP sockets, including for loopback, in
// these processes and their descendants. CDP uses pipes 3 and 4.
#include <errno.h>
#include <fcntl.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <signal.h>
#include <stddef.h>
#include <string.h>
#include <sys/prctl.h>
#include <sys/socket.h>
#include <sys/syscall.h>
#include <unistd.h>

#if defined(__x86_64__)
#define NATIVE_ARCH AUDIT_ARCH_X86_64
#elif defined(__aarch64__)
#define NATIVE_ARCH AUDIT_ARCH_AARCH64
#else
#error Unsupported capture architecture
#endif

#define LOAD(field) BPF_STMT(BPF_LD | BPF_W | BPF_ABS, offsetof(struct seccomp_data, field))
#define EQ(value, yes, no) BPF_JUMP(BPF_JMP | BPF_JEQ | BPF_K, value, yes, no)
#define DENY BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ERRNO | EPERM)
#define KILL BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_KILL_PROCESS)

static int isolate(void) {
    struct sock_filter rules[] = {
        LOAD(arch), EQ(NATIVE_ARCH, 1, 0), KILL,
        LOAD(nr),
        // Reject the x32 ABI as well as alternate syscall tables.
        BPF_JUMP(BPF_JMP | BPF_JGE | BPF_K, 0x40000000, 0, 1), KILL,
        EQ(SYS_io_uring_setup, 0, 1), DENY,
        EQ(SYS_pidfd_getfd, 0, 1), DENY,
        EQ(SYS_ptrace, 0, 1), DENY,
        EQ(SYS_process_vm_readv, 0, 1), DENY,
        EQ(SYS_process_vm_writev, 0, 1), DENY,
        // Only Unix-domain IPC for Chromium and its child processes.
        EQ(SYS_socket, 1, 0), EQ(SYS_socketpair, 0, 3),
        LOAD(args[0]), EQ(AF_UNIX, 1, 0), DENY,
        BPF_STMT(BPF_RET | BPF_K, SECCOMP_RET_ALLOW),
    };
    struct sock_fprog filter = { .len = sizeof(rules) / sizeof(rules[0]), .filter = rules };
    if (prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) ||
        prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &filter))
        return -1;
    if (socket(AF_INET, SOCK_STREAM, 0) != -1 || errno != EPERM ||
        socket(AF_INET6, SOCK_DGRAM, 0) != -1 || errno != EPERM)
        return -1;
    return 0;
}

// A fresh emptyDir, shared only by these two invocations. Kubernetes can
// report a container ready before main() has executed even one instruction.
// Never start untrusted code until PID 1 has installed both protections.
static const char ready[] = "/tmp/.capture-ready";

static int hold(void) {
    if (getpid() != 1 || syscall(SYS_close_range, 3, ~0U, 0) ||
        signal(SIGCHLD, SIG_IGN) == SIG_ERR)
        return 1;
    int fd = open(ready, O_CREAT | O_EXCL | O_WRONLY | O_NOFOLLOW, 0600);
    if (fd < 0 || close(fd))
        return 1;
    // Never exec a shell, sleep process or streaming entrypoint as PID 1.
    sleep(45);
    return 0;
}

static int claim_ready(void) {
    for (int i = 0; i < 200; i++) {
        if (unlink(ready) == 0)
            return 0;
        if (errno != ENOENT)
            break;
        usleep(10000);
    }
    return -1;
}

int main(int argc, char **argv) {
    if (getuid() == 0 || argc != 2 || isolate() ||
        prctl(PR_SET_DUMPABLE, 0L, 0L, 0L, 0L))
        return 1;
    if (strcmp(argv[1], "--hold") == 0)
        return hold();
    // The exec process becomes Chromium itself. There is no intermediary
    // left running, and only one command can consume the readiness marker.
    if (strcmp(argv[1], "--capture") != 0 || getpid() == 1 || claim_ready() ||
        dup2(0, 3) < 0 || dup2(1, 4) < 0)
        return 1;
    int null = open("/dev/null", O_RDWR);
    if (null < 0 || dup2(null, 0) < 0 || dup2(null, 1) < 0 || dup2(null, 2) < 0 ||
        syscall(SYS_close_range, 5, ~0U, 0))
        return 1;

    char *const args[] = {
        "/usr/lib/chromium/chromium", "--headless", "--remote-debugging-pipe",
        "--user-data-dir=/tmp/profile", "--no-first-run", "--no-default-browser-check",
        "--disable-background-networking", "--disable-extensions", "--disable-sync",
        "--disable-component-update", "--disable-gpu", "--deny-permission-prompts",
        "--disable-breakpad", "--disable-crash-reporter", "--disable-notifications",
        "--noerrdialogs", "--js-flags=--max-old-space-size=128", "about:blank", NULL
    };
    // No Kubernetes service environment or inherited credentials.
    char *const env[] = { "HOME=/tmp", "LANG=C.UTF-8", "PATH=/usr/bin:/bin", NULL };
    execve(args[0], args, env);
    return 1;
}
