"""Everstack client, the main entry point for the SDK."""

from __future__ import annotations

import os
from typing import Dict, Optional

from ._transport import AsyncTransport, Transport, _resolve_base_url
from .resources.agents import Agents, AsyncAgents
from .resources.audio import AsyncAudio, Audio
from .resources.channels import AsyncChannels, Channels
from .resources.chat import AsyncChat, Chat
from .resources.datasets import AsyncDatasets, Datasets
from .resources.decisions import AsyncDecisions, Decisions
from .resources.embeddings import AsyncEmbeddings, Embeddings
from .resources.evaluations import AsyncEvaluations, Evaluations
from .resources.identity import AsyncIdentity, Identity
from .resources.images import AsyncImages, Images
from .resources.issues import AsyncIssues, Issues
from .resources.memory import AsyncMemory, Memory
from .resources.models import AsyncModels, Models
from .resources.moderations import AsyncModerations, Moderations
from .resources.observability import AsyncObservability, Observability
from .resources.openai_agents import AsyncOpenAIAgents, OpenAIAgents
from .resources.rerank import AsyncRerank, Rerank
from .resources.responses import AsyncResponses, Responses
from .resources.traces import AsyncTraces, Traces


class Everstack:
    """Synchronous Everstack client.

    Example::

        from everstack import Everstack

        client = Everstack()
        response = client.chat.completions.create(
            model="@openai/gpt-4o",
            messages=[{"role": "user", "content": "Hello!"}],
        )
        print(response.choices[0].message.content)
    """

    chat: Chat
    embeddings: Embeddings
    models: Models
    audio: Audio
    images: Images
    moderations: Moderations
    decisions: Decisions
    rerank: Rerank
    responses: Responses
    agents: Agents
    datasets: Datasets
    evaluations: Evaluations
    observability: Observability
    traces: Traces
    memory: Memory
    openai_agents: OpenAIAgents
    identity: Identity
    channels: Channels
    issues: Issues

    def __init__(
        self,
        api_key: str = "",
        *,
        base_url: Optional[str] = None,
        provider: Optional[str] = None,
        org_id: Optional[str] = None,
        user_id: Optional[str] = None,
        headers: Optional[Dict[str, str]] = None,
        access_token: Optional[str] = None,
        timeout: float = 60.0,
    ) -> None:
        api_key = api_key or os.getenv("EVERSTACK_API_KEY", "")
        base_url = _resolve_base_url(base_url)
        auth_headers = dict(headers or {})
        if access_token:
            auth_headers["Authorization"] = f"Bearer {access_token}"
        self._transport = Transport(
            base_url=base_url,
            api_key=api_key,
            provider=provider,
            org_id=org_id,
            user_id=user_id,
            headers=auth_headers,
            timeout=timeout,
        )
        self._api_key = api_key

        self.chat = Chat(self._transport)
        self.embeddings = Embeddings(self._transport)
        self.models = Models(self._transport)
        self.audio = Audio(self._transport)
        self.images = Images(self._transport)
        self.moderations = Moderations(self._transport)
        self.rerank = Rerank(self._transport)
        self.decisions = Decisions(self._transport)
        self.responses = Responses(self._transport)
        self.agents = Agents(self._transport)
        self.datasets = Datasets(self._transport)
        self.evaluations = Evaluations(self._transport)
        self.observability = Observability(self._transport)
        self.traces = Traces(self._transport)
        self.memory = Memory(self._transport)
        self.openai_agents = OpenAIAgents(self._transport)
        self.identity = Identity(self._transport)
        self.channels = Channels(self._transport)
        self.issues = Issues(self._transport)

    def capture_exception(self, error: BaseException, **kwargs: object) -> Dict:
        """Report a caught exception so it surfaces as an Issue.

        Convenience delegate for :meth:`everstack.resources.traces.Traces.capture_exception`::

            try:
                ...
            except Exception as e:
                client.capture_exception(e, provider="openai", model="gpt-4o")
        """
        return self.traces.capture_exception(error, **kwargs)  # type: ignore[arg-type]

    def capture_message(self, message: str, **kwargs: object) -> Dict:
        """Report a free-form failure message as an Issue (ERROR level)."""
        return self.traces.capture_message(message, **kwargs)  # type: ignore[arg-type]

    def close(self) -> None:
        """Close the underlying HTTP client."""
        self._transport.close()

    def __enter__(self) -> "Everstack":
        return self

    def __exit__(self, *args: object) -> None:
        self.close()


class AsyncEverstack:
    """Asynchronous Everstack client.

    Example::

        from everstack import AsyncEverstack

        async with AsyncEverstack() as client:
            response = await client.chat.completions.create(
                model="@openai/gpt-4o",
                messages=[{"role": "user", "content": "Hello!"}],
            )
            print(response.choices[0].message.content)
    """

    chat: AsyncChat
    embeddings: AsyncEmbeddings
    models: AsyncModels
    audio: AsyncAudio
    images: AsyncImages
    moderations: AsyncModerations
    decisions: AsyncDecisions
    rerank: AsyncRerank
    responses: AsyncResponses
    agents: AsyncAgents
    datasets: AsyncDatasets
    evaluations: AsyncEvaluations
    observability: AsyncObservability
    traces: AsyncTraces
    memory: AsyncMemory
    openai_agents: AsyncOpenAIAgents
    identity: AsyncIdentity
    channels: AsyncChannels
    issues: AsyncIssues

    def __init__(
        self,
        api_key: str = "",
        *,
        base_url: Optional[str] = None,
        provider: Optional[str] = None,
        org_id: Optional[str] = None,
        user_id: Optional[str] = None,
        headers: Optional[Dict[str, str]] = None,
        access_token: Optional[str] = None,
        timeout: float = 60.0,
    ) -> None:
        api_key = api_key or os.getenv("EVERSTACK_API_KEY", "")
        base_url = _resolve_base_url(base_url)
        auth_headers = dict(headers or {})
        if access_token:
            auth_headers["Authorization"] = f"Bearer {access_token}"
        self._transport = AsyncTransport(
            base_url=base_url,
            api_key=api_key,
            provider=provider,
            org_id=org_id,
            user_id=user_id,
            headers=auth_headers,
            timeout=timeout,
        )
        self._api_key = api_key

        self.chat = AsyncChat(self._transport)
        self.embeddings = AsyncEmbeddings(self._transport)
        self.models = AsyncModels(self._transport)
        self.audio = AsyncAudio(self._transport)
        self.images = AsyncImages(self._transport)
        self.moderations = AsyncModerations(self._transport)
        self.rerank = AsyncRerank(self._transport)
        self.decisions = AsyncDecisions(self._transport)
        self.responses = AsyncResponses(self._transport)
        self.agents = AsyncAgents(self._transport)
        self.datasets = AsyncDatasets(self._transport)
        self.evaluations = AsyncEvaluations(self._transport)
        self.observability = AsyncObservability(self._transport)
        self.traces = AsyncTraces(self._transport)
        self.memory = AsyncMemory(self._transport)
        self.openai_agents = AsyncOpenAIAgents(self._transport)
        self.identity = AsyncIdentity(self._transport)
        self.channels = AsyncChannels(self._transport)
        self.issues = AsyncIssues(self._transport)

    async def capture_exception(self, error: BaseException, **kwargs: object) -> Dict:
        """Async mirror of :meth:`Everstack.capture_exception`."""
        return await self.traces.capture_exception(error, **kwargs)  # type: ignore[arg-type]

    async def capture_message(self, message: str, **kwargs: object) -> Dict:
        """Async mirror of :meth:`Everstack.capture_message`."""
        return await self.traces.capture_message(message, **kwargs)  # type: ignore[arg-type]

    async def close(self) -> None:
        """Close the underlying HTTP client."""
        await self._transport.close()

    async def __aenter__(self) -> "AsyncEverstack":
        return self

    async def __aexit__(self, *args: object) -> None:
        await self.close()
