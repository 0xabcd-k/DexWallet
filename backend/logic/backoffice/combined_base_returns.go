package backoffice

import "github.com/0xabcd-k/DexWallet/backend/logic/deposit"

func (s *Service) CombinedBaseReturns() *deposit.BaseReturns {
	if !s.localPaymentsEnabled || s.accounts == nil {
		return nil
	}
	return deposit.NewBaseReturns(s.store.conn, s.tx, s.accounts)
}
