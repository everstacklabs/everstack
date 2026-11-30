import asyncio
import unittest
from everstack.resources.agents import _Sandboxes, _AsyncSandboxes


class FakeTransport:
    def __init__(self, state="completed"):
        self.state = state
        self.calls = []

    def request(self, method, path, **kwargs):
        self.calls.append((method, path, kwargs))
        if path.endswith("backup-settings"):
            return {"policy": {"enabled": True, "beforeRiskyAction": True, "required": False}}
        return {"operationId": "op", "checkpointId": "point", "state": self.state}


class FakeAsyncTransport(FakeTransport):
    async def request(self, method, path, **kwargs):
        return super().request(method, path, **kwargs)


class SandboxRecoveryTests(unittest.TestCase):
    def test_required_protection_precedes_action(self):
        transport = FakeTransport("failed")
        resource = _Sandboxes(transport)
        actions = []
        with self.assertRaises(RuntimeError):
            resource.with_checkpoint("source", "key", lambda: actions.append("run"))
        self.assertEqual(actions, [])
        transport.state = "completed"
        resource.with_checkpoint("source", "key", lambda: actions.append("run"))
        self.assertEqual(actions, ["run"])
        self.assertEqual(transport.calls[0][1], "/v1/sandbox/source/checkpoints")
        self.assertEqual(transport.calls[0][2]["json_body"]["idempotency_key"], "key")

    def test_async_required_protection(self):
        async def run():
            actions = []
            async def action():
                actions.append("run")
                return 7
            transport = FakeAsyncTransport("failed")
            resource = _AsyncSandboxes(transport)
            with self.assertRaises(RuntimeError):
                await resource.with_checkpoint("source", "key", action)
            self.assertEqual(actions, [])
            transport.state = "completed"
            self.assertEqual(await resource.with_checkpoint("source", "key", action), 7)
            self.assertEqual(actions, ["run"])
        asyncio.run(run())

    def test_optional_policy_does_not_repeat_action(self):
        actions = []
        def action():
            actions.append("run")
            raise ValueError("action failed")
        with self.assertRaisesRegex(ValueError, "action failed"):
            _Sandboxes(FakeTransport("failed")).with_backup_policy("source", "key", action)
        self.assertEqual(actions, ["run"])

    def test_resource_paths_escape_identifiers(self):
        transport = FakeTransport()
        _Sandboxes(transport).restore_checkpoint("point/foreign", idempotency_key="key")
        self.assertEqual(transport.calls[0][1], "/v1/sandbox-recovery/checkpoints/point%2Fforeign/restore")
