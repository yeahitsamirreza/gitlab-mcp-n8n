import { useState, useRef, useEffect, FormEvent } from 'react';
import ReactMarkdown from 'react-markdown';
import {
  Send,
  Settings,
  RotateCcw,
  Terminal,
  Bot,
  User,
  Loader2,
  CheckCircle2,
  AlertCircle,
} from 'lucide-react';

interface Message {
  id: string;
  role: 'user' | 'assistant' | 'error';
  content: string;
  timestamp: string;
}

const generateSessionId = () =>
  `sre-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;

export default function App() {
  const [webhookUrl, setWebhookUrl] = useState<string>(
    () => localStorage.getItem('n8n_chat_webhook_url') || ''
  );
  const [showSettings, setShowSettings] = useState<boolean>(!webhookUrl);
  const [sessionId, setSessionId] = useState<string>(generateSessionId);
  const [input, setInput] = useState<string>('');
  const [loading, setLoading] = useState<boolean>(false);
  const [messages, setMessages] = useState<Message[]>([
    {
      id: 'welcome',
      role: 'assistant',
      content:
        'Paste a failed **GitLab Job URL** or describe a CI/CD pipeline issue. I will fetch the job logs and recent commits via GitLab MCP and identify whether it is **Developer-side** or **Operation-side**.',
      timestamp: new Date().toLocaleTimeString(),
    },
  ]);

  const bottomRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [messages, loading]);

  const saveWebhookUrl = (value: string) => {
    setWebhookUrl(value);
    localStorage.setItem('n8n_chat_webhook_url', value.trim());
  };

  const resetSession = () => {
    setSessionId(generateSessionId());
    setMessages([
      {
        id: 'welcome-reset',
        role: 'assistant',
        content: 'New troubleshooting session started. Paste a failed GitLab Job URL to begin.',
        timestamp: new Date().toLocaleTimeString(),
      },
    ]);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = input.trim();
    if (!trimmed || loading) return;

    if (!webhookUrl.trim()) {
      setShowSettings(true);
      return;
    }

    const userMsg: Message = {
      id: `u-${Date.now()}`,
      role: 'user',
      content: trimmed,
      timestamp: new Date().toLocaleTimeString(),
    };

    setMessages((prev) => [...prev, userMsg]);
    setInput('');
    setLoading(true);

    try {
      const res = await fetch(webhookUrl.trim(), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          action: 'sendMessage',
          sessionId,
          chatInput: trimmed,
        }),
      });

      if (!res.ok) {
        throw new Error(`HTTP ${res.status} ${res.statusText}`);
      }

      const data = await res.json();
      const reply =
        (Array.isArray(data)
          ? data[0]?.output || data[0]?.text
          : data?.output || data?.text) || JSON.stringify(data, null, 2);

      setMessages((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          role: 'assistant',
          content: reply,
          timestamp: new Date().toLocaleTimeString(),
        },
      ]);
    } catch (err) {
      const errorText = err instanceof Error ? err.message : 'Unknown error';
      setMessages((prev) => [
        ...prev,
        {
          id: `e-${Date.now()}`,
          role: 'error',
          content: `Request failed: **${errorText}**. Verify your n8n Chat Trigger URL is active and CORS allows \`http://localhost:3000\`.`,
          timestamp: new Date().toLocaleTimeString(),
        },
      ]);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="flex flex-col h-screen max-w-4xl mx-auto border-x border-slate-800 bg-slate-950">
      {/* Header */}
      <header className="flex items-center justify-between px-5 py-3.5 border-b border-slate-800 bg-slate-900/80">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-lg bg-emerald-500/10 border border-emerald-500/30">
            <Terminal className="w-5 h-5 text-emerald-400" />
          </div>
          <div>
            <h1 className="font-semibold text-slate-100 text-sm sm:text-base">
              GitLab CI/CD ChatOps Agent
            </h1>
            <p className="text-xs text-slate-400">
              n8n + GitLab MCP • Session: <span className="font-mono">{sessionId}</span>
            </p>
          </div>
        </div>

        <div className="flex items-center gap-2">
          <span
            className={`hidden sm:inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-full border ${
              webhookUrl
                ? 'bg-emerald-500/10 text-emerald-400 border-emerald-500/30'
                : 'bg-amber-500/10 text-amber-400 border-amber-500/30'
            }`}
          >
            {webhookUrl ? (
              <>
                <CheckCircle2 className="w-3.5 h-3.5" /> Connected
              </>
            ) : (
              <>
                <AlertCircle className="w-3.5 h-3.5" /> Set Webhook
              </>
            )}
          </span>
          <button
            onClick={resetSession}
            title="New Session"
            className="p-2 rounded-lg text-slate-400 hover:text-slate-100 hover:bg-slate-800 transition"
          >
            <RotateCcw className="w-4 h-4" />
          </button>
          <button
            onClick={() => setShowSettings((s) => !s)}
            title="Webhook Settings"
            className="p-2 rounded-lg text-slate-400 hover:text-slate-100 hover:bg-slate-800 transition"
          >
            <Settings className="w-4 h-4" />
          </button>
        </div>
      </header>

      {/* Settings Drawer */}
      {showSettings && (
        <div className="px-5 py-3.5 bg-slate-900 border-b border-slate-800">
          <label className="block text-xs font-medium text-slate-300 mb-1.5">
            n8n Chat Trigger Webhook URL
          </label>
          <div className="flex gap-2">
            <input
              type="url"
              value={webhookUrl}
              onChange={(e) => saveWebhookUrl(e.target.value)}
              placeholder="https://your-n8n-instance/webhook/<id>/chat"
              className="flex-1 px-3 py-2 text-sm font-mono rounded-lg bg-slate-950 border border-slate-700 text-slate-100 focus:outline-none focus:border-emerald-500"
            />
            <button
              onClick={() => setShowSettings(false)}
              className="px-4 py-2 text-sm font-medium rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white transition"
            >
              Done
            </button>
          </div>
          <p className="mt-1.5 text-xs text-slate-500">
            In n8n, open the <strong>When chat message received</strong> node, enable{' '}
            <strong>Make Chat Publicly Available</strong>, and set Allowed Origins (CORS) to{' '}
            <code>http://localhost:3000</code>.
          </p>
        </div>
      )}

      {/* Messages */}
      <main className="flex-1 overflow-y-auto px-5 py-6 space-y-5">
        {messages.map((msg) => (
          <div
            key={msg.id}
            className={`flex gap-3 ${msg.role === 'user' ? 'justify-end' : 'justify-start'}`}
          >
            {msg.role !== 'user' && (
              <div
                className={`w-8 h-8 rounded-lg flex items-center justify-center shrink-0 border ${
                  msg.role === 'error'
                    ? 'bg-red-500/10 border-red-500/30 text-red-400'
                    : 'bg-slate-800 border-slate-700 text-emerald-400'
                }`}
              >
                <Bot className="w-4 h-4" />
              </div>
            )}

            <div
              className={`max-w-[82%] rounded-xl px-4 py-3 text-sm leading-relaxed ${
                msg.role === 'user'
                  ? 'bg-emerald-600 text-white'
                  : msg.role === 'error'
                  ? 'bg-red-950/50 border border-red-800/60 text-red-200'
                  : 'bg-slate-900 border border-slate-800 text-slate-200'
              }`}
            >
              <div className="prose prose-invert prose-sm max-w-none break-words [&_pre]:bg-slate-950 [&_pre]:p-3 [&_pre]:rounded-lg [&_pre]:overflow-x-auto [&_code]:font-mono">
                <ReactMarkdown>{msg.content}</ReactMarkdown>
              </div>
              <div className="mt-1.5 text-[10px] opacity-60 text-right">{msg.timestamp}</div>
            </div>

            {msg.role === 'user' && (
              <div className="w-8 h-8 rounded-lg bg-emerald-600/20 border border-emerald-500/30 text-emerald-300 flex items-center justify-center shrink-0">
                <User className="w-4 h-4" />
              </div>
            )}
          </div>
        ))}

        {loading && (
          <div className="flex items-center gap-3 text-sm text-slate-400">
            <div className="w-8 h-8 rounded-lg bg-slate-800 border border-slate-700 flex items-center justify-center">
              <Loader2 className="w-4 h-4 animate-spin text-emerald-400" />
            </div>
            <span>Analyzing GitLab job logs and commits via MCP...</span>
          </div>
        )}
        <div ref={bottomRef} />
      </main>

      {/* Input Bar */}
      <form
        onSubmit={handleSubmit}
        className="p-4 border-t border-slate-800 bg-slate-900/60 flex gap-2"
      >
        <input
          type="text"
          value={input}
          onChange={(e) => setInput(e.target.value)}
          placeholder="Paste failed GitLab job URL (e.g. https://gitlab.example.com/org/repo/-/jobs/123456)..."
          disabled={loading}
          className="flex-1 px-4 py-2.5 text-sm rounded-lg bg-slate-950 border border-slate-700 text-slate-100 placeholder-slate-500 focus:outline-none focus:border-emerald-500 disabled:opacity-50"
        />
        <button
          type="submit"
          disabled={loading || !input.trim()}
          className="px-4 py-2.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white font-medium text-sm flex items-center gap-2 transition"
        >
          <Send className="w-4 h-4" />
          Send
        </button>
      </form>
    </div>
  );
}
