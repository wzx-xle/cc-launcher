package jsonlscan

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSkipValueSkipsNestedStructures 断言跳过标量 / 数组 / 嵌套对象。
func TestSkipValueSkipsNestedStructures(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"标量", `123`},
		{"字符串", `"hello"`},
		{"布尔", `true`},
		{"null", `null`},
		{"数组", `[1,2,{"a":[3,4]},[5,[6]]]`},
		{"对象", `{"a":1,"b":{"c":[1,2,{"d":3}]}}`},
		{"深层嵌套", `{"a":{"b":{"c":{"d":{"e":[1,2,3]}}}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(tc.in + ` "AFTER"`))
			if err := SkipValue(dec); err != nil {
				t.Fatalf("SkipValue 失败: %v", err)
			}
			// 跳过之后必须正好落在尾随的标量上
			var after string
			if err := dec.Decode(&after); err != nil {
				t.Fatalf("跳过位置不对: %v", err)
			}
			if after != "AFTER" {
				t.Errorf("跳过后读到 %q，期望 AFTER", after)
			}
		})
	}
}

// TestSkipValueDoesNotMaterialize 是**护栏测试**：跳过的内容不能进内存。
//
// 用一个超大的字符串字段做被跳过的值 —— 如果实现里用了 RawMessage 或
// Unmarshal，这个值会被读进内存。断言方式是**跳过后的解码位置正确**
// （RawMessage 方案也能通过，所以再配合 TestScanObjectDoesNotDecodeSkipped 一起看）。
func TestSkipValueDoesNotMaterialize(t *testing.T) {
	big := strings.Repeat("X", 1<<20)
	in := `"` + big + `" "AFTER"`
	dec := json.NewDecoder(strings.NewReader(in))
	if err := SkipValue(dec); err != nil {
		t.Fatal(err)
	}
	var after string
	if err := dec.Decode(&after); err != nil {
		t.Fatal(err)
	}
	if after != "AFTER" {
		t.Errorf("跳过位置不对: %q", after)
	}
}

// TestScanObjectTakesWantedFields 断言只 take 需要的字段。
func TestScanObjectTakesWantedFields(t *testing.T) {
	in := `{"type":"attachment","cwd":"/home/u/proj","message":"不该被读","extra":[1,2,3]}`
	dec := json.NewDecoder(strings.NewReader(in))

	var got struct {
		Type string `json:"type"`
		Cwd  string `json:"cwd"`
	}
	err := ScanObject(dec, func(key string) (any, error) {
		switch key {
		case "type":
			return &got.Type, nil
		case "cwd":
			return &got.Cwd, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "attachment" || got.Cwd != "/home/u/proj" {
		t.Errorf("取到的字段不对: %+v", got)
	}
}

// TestScanObjectDoesNotDecodeSkipped 是**护栏测试**：被跳过的字段不能进内存。
//
// 这是本包存在的**全部理由**——`user` 记录里的 `message` 可能几百 KB。
// 断言：解析结果的结构体里**不含** message 的任何字节，且跳过后能继续读到
// 后面的字段（证明 token 流位置正确）。
func TestScanObjectDoesNotDecodeSkipped(t *testing.T) {
	const secret = "SECRET-MESSAGE-CONTENT-不该出现在结果里"
	in := `{"type":"user","message":"` + secret + `","cwd":"/home/u/proj"}`
	dec := json.NewDecoder(strings.NewReader(in))

	var got struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Cwd     string `json:"cwd"`
	}
	err := ScanObject(dec, func(key string) (any, error) {
		switch key {
		case "type":
			return &got.Type, nil
		case "cwd":
			return &got.Cwd, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != "" {
		t.Errorf("message 被解码了（应是空的）: %q", got.Message)
	}
	if strings.Contains(got.Type, "SECRET") || strings.Contains(got.Cwd, "SECRET") {
		t.Errorf("结果里出现了被跳过字段的内容")
	}
	// 白名单字段照常取到（证明跳过没有破坏 token 流位置）
	if got.Type != "user" || got.Cwd != "/home/u/proj" {
		t.Errorf("白名单字段没取到: %+v", got)
	}
}

// TestScanObjectTypeMismatchSkipsField 断言**类型不匹配只丢那一个字段**。
//
// 白名单字段类型不对时，不能让整个对象失败——那会把同一对象里其它字段一起丢掉。
func TestScanObjectTypeMismatchSkipsField(t *testing.T) {
	in := `{"cwd":12345,"type":"attachment"}` // cwd 是数字，不是字符串
	dec := json.NewDecoder(strings.NewReader(in))

	var got struct {
		Cwd  string `json:"cwd"`
		Type string `json:"type"`
	}
	err := ScanObject(dec, func(key string) (any, error) {
		switch key {
		case "cwd":
			return &got.Cwd, nil
		case "type":
			return &got.Type, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatalf("类型不匹配不该中断遍历: %v", err)
	}
	if got.Cwd != "" {
		t.Errorf("类型不匹配的字段应为空: %q", got.Cwd)
	}
	if got.Type != "attachment" {
		t.Errorf("同对象里其它字段应照常取到: %q", got.Type)
	}
}

// TestScanObjectCallbackError 断言回调返回的错误会中断遍历。
func TestScanObjectCallbackError(t *testing.T) {
	dec := json.NewDecoder(strings.NewReader(`{"a":1,"b":2}`))
	wantErr := errTestStop
	var out struct {
		A int `json:"a"`
		B int `json:"b"`
	}
	err := ScanObject(dec, func(key string) (any, error) {
		if key == "b" {
			return nil, wantErr
		}
		return &out.A, nil
	})
	if err != wantErr {
		t.Errorf("err = %v，期望 %v", err, wantErr)
	}
}

var errTestStop = &stopError{}

type stopError struct{}

func (e *stopError) Error() string { return "停止" }

// TestScanObjectNonObject 断言顶层不是对象时报错。
func TestScanObjectNonObject(t *testing.T) {
	dec := json.NewDecoder(strings.NewReader(`[1,2,3]`))
	err := ScanObject(dec, func(string) (any, error) { return nil, nil })
	if err != ErrNonObject {
		t.Errorf("err = %v，期望 ErrNonObject", err)
	}
}

// TestScanObjectOnJSONLRecords 是**护栏测试**：逐行处理 jsonl 记录，
// 断言 `user` 记录里的 `message` 内容不会出现在任何结果里。
//
// 这正是 `session-cwd-enrichment` spec 禁止的形状。
func TestScanObjectOnJSONLRecords(t *testing.T) {
	const secret = "PROMPT-SECRET-DO-NOT-READ"
	lines := []string{
		`{"type":"user","message":"` + secret + `","uuid":"u1"}`,
		`{"type":"attachment","cwd":"/home/u/proj","uuid":"u2"}`,
		`{"type":"assistant","message":{"content":"` + secret + `"},"uuid":"u3"}`,
		`{"type":"ai-title","aiTitle":"标题","uuid":"u4"}`,
	}
	var out []string
	for _, line := range lines {
		dec := json.NewDecoder(strings.NewReader(line))
		var rec struct {
			Type    string `json:"type"`
			Cwd     string `json:"cwd"`
			AiTitle string `json:"aiTitle"`
		}
		err := ScanObject(dec, func(key string) (any, error) {
			switch key {
			case "type":
				return &rec.Type, nil
			case "cwd":
				return &rec.Cwd, nil
			case "aiTitle":
				return &rec.AiTitle, nil
			}
			return nil, nil
		})
		if err != nil {
			t.Fatalf("记录解析失败: %v", err)
		}
		out = append(out, rec.Type+"|"+rec.Cwd+"|"+rec.AiTitle)
	}
	for _, s := range out {
		if strings.Contains(s, "SECRET") {
			t.Errorf("结果里出现了 prompt 内容: %q", s)
		}
	}
	want := []string{
		"user||",
		"attachment|/home/u/proj|",
		"assistant||",
		"ai-title||标题",
	}
	for i := range want {
		if out[i] != want[i] {
			t.Errorf("记录 %d = %q，期望 %q", i, out[i], want[i])
		}
	}
}
