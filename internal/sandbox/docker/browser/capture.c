// The capture command runs once over pods/exec, never the streaming entrypoint.
// Chromium receives CDP on pipes 3 and 4 and has no IP sockets, even on lo.
// Fail closed on an unsupported CPU, kernel, or container runtime.
#include <errno.h>
#include <fcntl.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/seccomp.h>
#include <stddef.h>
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

int main(void) {
    if (getuid() == 0 || dup2(0, 3) < 0 || dup2(1, 4) < 0)
        return 1;
    int null = open("/dev/null", O_RDWR);
    if (null < 0 || dup2(null, 0) < 0 || dup2(null, 1) < 0 || dup2(null, 2) < 0 ||
        syscall(SYS_close_range, 5, ~0U, 0) || isolate())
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
