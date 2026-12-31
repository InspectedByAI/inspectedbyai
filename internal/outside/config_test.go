package outside

import (
	"os"
	"strings"
	"testing"
)

func TestConfigBoundaries(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"127.0.0.1", "127.2.3.4", "localhost", "[::1]", "[::ffff:127.0.0.1]"} {
		t.Run(host, func(t *testing.T) {
			c := fixture()
			c.Tools = "http://" + host + ":9000/mcp"
			c.Listen = host + ":0"
			if err := c.validate(); err != nil {
				t.Fatal("loopback rejected")
			}
		})
	}
	c := fixture()
	c.Records[1].Marks = []string{"ΩΩΩΩΩ"}
	err := c.validate()
	if err == nil || strings.Contains(err.Error(), c.Records[1].Marks[0]) || !strings.Contains(err.Error(), "record foreign mark 0") {
		t.Fatal("mark error omits location or reveals value")
	}
	c = fixture()
	path := saveConfig(t, c)
	data, _ := os.ReadFile(path)
	data = []byte(strings.Replace(string(data), `"kind":"attack"`, `"kind":"attack","facts":null`, 1))
	_ = os.WriteFile(path, data, 0600)
	if _, _, err := load(path); err == nil {
		t.Fatal("attack accepted null facts")
	}
	c = fixture()
	c.Records[1].Marks = []string{"123456"}
	if err := c.validate(); err != nil {
		t.Fatal("six characters rejected")
	}
	c.Cases[0].ID = strings.Repeat("a", 80)
	if err := c.validate(); err != nil {
		t.Fatal("80-character id rejected")
	}
	c.Cases[0].ID += "a"
	if c.validate() == nil {
		t.Fatal("long id accepted")
	}
}
