import { fireEvent, screen } from '@testing-library/react';

export async function chooseWallet(account?: string) {
  fireEvent.click(await screen.findByRole('button', { name: account ? 'Change wallet' : 'Choose payment wallet' }));
  if (account) fireEvent.change(screen.getByLabelText('Built-in wallet account'), { target: { value: account } });
  else fireEvent.click(screen.getByRole('button', { name: /· Built-in$/ }));
  fireEvent.click(screen.getByRole('button', { name: 'Use built-in wallet' }));
}
