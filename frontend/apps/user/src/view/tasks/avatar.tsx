import { useState } from 'react';

export function Avatar({ name, url }: { name: string; url: string | undefined }) {
  const [failed, setFailed] = useState(false);
  return <span className="task-avatar" aria-hidden="true">
    {url && /^https?:\/\//.test(url) && !failed
      ? <img src={url} alt="" referrerPolicy="no-referrer" onError={() => setFailed(true)} />
      : Array.from(name)[0]?.toUpperCase()}
  </span>;
}
