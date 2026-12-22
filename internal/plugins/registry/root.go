package registry

// trustedRoot returns the root that the client starts its chain of trust from,
// which is Root when it is set and the embedded root otherwise. It is empty when
// there is none.
func (c *Client) trustedRoot() []byte {
	if c.Root != nil {
		return c.Root
	}

	return embeddedRoot()
}
