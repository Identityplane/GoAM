'use client';

import { useState } from 'react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { AuthStepProps } from './types';

export function TotpStep({ prompts, isLoading, onContinue, error }: AuthStepProps) {
  const [code, setCode] = useState('');
  return (
    <form className="space-y-4" onSubmit={event => {
      event.preventDefault();
      onContinue({ totpVerification: code });
      setCode('');
    }}>
      {prompts?.totpImageUrl && <div>
        <p>Scan this QR code with your authenticator app.</p>
        <img src={prompts.totpImageUrl} alt="Authenticator setup QR code" />
        <p>Manual setup key: <code>{prompts.totpSecret}</code></p>
      </div>}
      <label>Authenticator code
        <Input required autoComplete="one-time-code" inputMode="numeric" pattern="[0-9]{6}" value={code} onChange={e => setCode(e.target.value)} />
      </label>
      {error && <p role="alert">{error}</p>}
      <Button type="submit" disabled={isLoading}>Verify code</Button>
    </form>
  );
}
