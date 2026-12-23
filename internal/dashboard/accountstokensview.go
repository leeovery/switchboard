package dashboard

func (f Frame) accountsTokens() tokensTable {
	s := f.Accounts
	return tokensTable{
		page: s.Tokens, rows: f.Period.Length().Rows(), period: f.Period, dial: f.Dial, split: s.TokensSplit, accounts: s.Accounts,
		width: f.Width, viewRows: f.viewRows(), scroll: f.Scroll,
	}
}

func (f Frame) tokensForm() accountsForm {
	if f.Accounts.Tokens == nil {
		return accountsForm{}
	}
	t, top := f.accountsTokens(), f.top()
	return accountsForm{
		draw:      t.draw,
		scrolling: t.scrolling(top),
		scrolls: func() (x, y, width, rows int) {
			placed, _ := t.placed(top)
			return 0, placed.first, f.Width, placed.rows
		},
	}
}
