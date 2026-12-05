"""Agents resource example."""

from everstack import Everstack

def main() -> None:
    client = Everstack()

    # List agents
    agents = client.agents.list()
    for agent in agents.get("agents", []):
        print(f"  {agent['name']} ({agent['id']})")

    # Create a session
    session = client.agents.sessions.create(agent_id="agent_abc123")["session"]
    print(f"Session: {session['id']}")

    # Send a message
    response = client.agents.sessions.run_turn(
        session_id=session["id"],
        user_input="Hello, agent!",
    )
    print(f"Response: {response}")

    # List memories
    memories = client.agents.memories.list(agent_id="agent_abc123")
    for mem in memories.get("memories", []):
        print(f"  Memory: {mem['content'][:80]}...")
    client.close()


if __name__ == "__main__":
    main()
