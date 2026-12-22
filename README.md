# GitLab CI/CD ChatOps Agent (n8n + MCP)

An AI-driven ChatOps workflow for n8n that automatically debugs GitLab CI/CD pipeline failures using the Model Context Protocol (MCP) and OpenAI.

![Architecture](architecture.png)

## 🚀 What it does
When a developer drops a failed GitLab Job URL into chat, this AI agent automatically:
1. Extracts the Job ID and Pipeline ID.
2. Fetches the job output logs.
3. Analyzes recent commits and diffs to find the root cause.
4. Categorizes the issue as **Developer-side** (e.g., syntax error, failed tests) or **Operation-side** (e.g., runner out of memory, expired secrets).
5. Suggests an actionable fix directly to the developer.

## 🛠 Prerequisites
* [n8n](https://n8n.io/) instance (version supporting MCP & Advanced AI).
* OpenAI API Key.
* GitLab Personal/Project Access Token.
* Docker (to host the GitLab MCP server).

## 🐳 Deploying the GitLab MCP Server (SSE Mode)
This workflow uses the open-source [zereight/gitlab-mcp](https://github.com/zereight/gitlab-mcp) server running in SSE (Server-Sent Events) mode.

Run the MCP server with Docker (replace the placeholders with your own values):

```bash
docker run -d --name gitlab-mcp \
  -p 3002:3002 \
  -e HOST="0.0.0.0" \
  -e PORT="3002" \
  -e SSE="true" \
  -e SSE_AUTH_TOKEN="replace-with-a-strong-secret" \
  -e GITLAB_PERSONAL_ACCESS_TOKEN="glpat-xxxxxxxxxxxxxxxxxxxx" \
  -e GITLAB_API_URL="https://gitlab.example.com/api/v4" \
  -e GITLAB_PERMISSION_MODE="readonly" \
  -e USE_PIPELINE="true" \
  zereight050/gitlab-mcp:latest
```

> **Note:** Setting `GITLAB_PERMISSION_MODE="readonly"` is recommended for troubleshooting agents so the AI can inspect logs and commits without modifying repositories.

## 📥 Installation
1. Download `workflow-template.json` from this repository.
2. Open your n8n instance and create a new workflow.
3. Click the `...` menu in the top-right corner and select **Import from File** (or paste the JSON directly onto the canvas).
4. Configure your **OpenAI** and **GitLab MCP** credentials (see below).
5. Activate the workflow.

## 🔌 Setting up the GitLab MCP Connection in n8n
1. In your n8n left sidebar, go to **Credentials** → **Add Credential**.
2. Search for **MCP Client (SSE API)**.
3. Enter your connection details:
   * **SSE Endpoint:** `http://<your-mcp-host>:3002/sse`
   * **Authentication / Header:** `Authorization: Bearer <your-SSE_AUTH_TOKEN>`
4. Save the credential.
5. Open the imported workflow, double-click each **MCP Client Tool** node, and select your newly created **GitLab MCP** credential from the dropdown.

## 💡 Customization
You can replace the default **Chat Trigger** node with your preferred team messaging platform (Slack, Rocket.Chat, Microsoft Teams, Telegram, etc.).

## 💬 Running the ChatOps Web UI (Optional)
This repository includes a React + TypeScript ChatOps panel packaged with Docker Compose.

1. Start the UI:
   ```bash
   docker compose up -d --build
   ```
2. Open `http://localhost:3000` in your browser.
3. In n8n, open the **When chat message received** node, enable **Make Chat Publicly Available**, add `http://localhost:3000` to **Allowed Origins (CORS)**, and copy the **Chat URL**.
4. Paste the Chat URL into the UI settings bar and start troubleshooting failed GitLab jobs.
