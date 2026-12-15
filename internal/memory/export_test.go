package memory

func OpenFileCount(stores *Stores) int {
	stores.mutex.Lock()
	defer stores.mutex.Unlock()
	return len(stores.open)
}
