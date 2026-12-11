package backoffice

import "github.com/0xabcd-k/DexWallet/backend/logic/solreturn"

func (s *Service) CombinedSolReturns() *solreturn.Service {
	if !s.localPaymentsEnabled || s.accounts == nil {
		return nil
	}
	return solreturn.New(s.store.conn, s.tx, s.accounts)
}
