// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/govue/api"

	"github.com/ostendorf-cloud/calbridge/internal/httpapi"
	"github.com/ostendorf-cloud/calbridge/internal/storage"
)

// tool is one MCP tool. A tool that changes something sets write, and only
// a token of scope write may call it. A tool that shares a calendar sets
// limited, and its calls spend the user's grant budget, the same budget
// idea the web route for a grant has.
type tool struct {
	name        string
	description string
	write       bool
	limited     bool
	schema      map[string]any
	run         func(ctx context.Context, userID uuid.UUID, audit httpapi.Audit, args json.RawMessage) (any, error)
}

// ToolNames lists the tools in the order tools/list answers them, so a
// test and the docs can name the surface without a second list.
func ToolNames() []string {
	tools := (&Server{}).buildTools()
	names := make([]string, 0, len(tools))

	for _, t := range tools {
		names = append(names, t.name)
	}

	return names
}

func objectSchema(required []string, properties map[string]any) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func levelProperty(description string) map[string]any {
	return map[string]any{
		"type":        "string",
		"enum":        []string{"full", "title_time", "busy_block"},
		"description": description,
	}
}

// decodeArgs reads a tool's arguments strictly: an unknown field is a
// mistake the caller should hear about, not one to ignore.
func decodeArgs(raw json.RawMessage, into any) error {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = json.RawMessage("{}")
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	if err := dec.Decode(into); err != nil {
		return api.Invalid("the arguments do not match the tool's input schema")
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return api.Invalid("the arguments do not match the tool's input schema")
	}

	return nil
}

// readTool builds a tool that takes no arguments and answers part of the
// topology. Every read goes through Graph.Topology, so a read tool sees
// exactly what the web canvas shows the same user.
func (s *Server) readTool(name, description string, pick func(httpapi.Topology) any) tool {
	return tool{
		name:        name,
		description: description,
		schema:      objectSchema(nil, map[string]any{}),
		run: func(ctx context.Context, userID uuid.UUID, _ httpapi.Audit, args json.RawMessage) (any, error) {
			if err := decodeArgs(args, &struct{}{}); err != nil {
				return nil, err
			}

			topology, err := s.graph.Topology(ctx, userID)
			if err != nil {
				return nil, err
			}

			return pick(topology), nil
		},
	}
}

func (s *Server) buildTools() []tool {
	var g *httpapi.Graph
	if s != nil {
		g = s.graph
	}

	reads := []tool{
		s.readTool("list_topology",
			"Everything in one answer: accounts, calendars, edges, grants and what each detail level copies.",
			func(t httpapi.Topology) any { return t }),
		s.readTool("list_connections",
			"The connected accounts. Shows the provider and a display name, never a credential.",
			func(t httpapi.Topology) any { return t.Accounts }),
		s.readTool("list_calendars",
			"The calendars of the accounts, and the calendars others shared with this user.",
			func(t httpapi.Topology) any { return t.Calendars }),
		s.readTool("list_edges",
			"The edges: one-way copies from a source calendar to a target calendar at a detail level.",
			func(t httpapi.Topology) any { return t.Edges }),
		s.readTool("list_grants",
			"The grants this user gave and received. A grant caps the detail level of an edge.",
			func(t httpapi.Topology) any { return t.Grants }),
	}

	writes := []tool{
		{
			name: "create_edge",
			description: "Create an edge between two existing calendars. The target must already exist: " +
				"this tool never creates a calendar at a provider. The detail level may not exceed a grant.",
			write: true,
			schema: objectSchema([]string{"source_calendar_id", "target_calendar_id", "detail_level"}, map[string]any{
				"source_calendar_id": stringProperty("Id of the calendar events are read from."),
				"target_calendar_id": stringProperty("Id of the existing calendar events are copied to."),
				"detail_level":       levelProperty("How much of an event is copied."),
			}),
			run: func(ctx context.Context, userID uuid.UUID, audit httpapi.Audit, args json.RawMessage) (any, error) {
				var in struct {
					Source string `json:"source_calendar_id"`
					Target string `json:"target_calendar_id"`
					Level  string `json:"detail_level"`
				}

				if err := decodeArgs(args, &in); err != nil {
					return nil, err
				}

				return g.CreateEdge(ctx, userID, httpapi.EdgeInput{
					SourceCalendarID: in.Source, TargetCalendarID: in.Target, DetailLevel: in.Level,
				}, audit)
			},
		},
		{
			name:        "update_edge",
			description: "Change the detail level of an edge. It may not exceed a grant.",
			write:       true,
			schema: objectSchema([]string{"edge_id", "detail_level"}, map[string]any{
				"edge_id":      stringProperty("Id of the edge."),
				"detail_level": levelProperty("The new detail level."),
			}),
			run: func(ctx context.Context, userID uuid.UUID, audit httpapi.Audit, args json.RawMessage) (any, error) {
				var in struct {
					EdgeID string `json:"edge_id"`
					Level  string `json:"detail_level"`
				}

				if err := decodeArgs(args, &in); err != nil {
					return nil, err
				}

				return g.UpdateEdge(ctx, userID, in.EdgeID, in.Level, audit)
			},
		},
		{
			name: "create_grant",
			description: "Share one of this user's calendars with another account at a maximum detail level. " +
				"The grantee may then create edges from it up to that level. Rate limited like the web route.",
			write:   true,
			limited: true,
			schema: objectSchema([]string{"grantee_email", "calendar_id", "max_detail_level"}, map[string]any{
				"grantee_email":    stringProperty("Email address of the account that receives the grant."),
				"calendar_id":      stringProperty("Id of the calendar to share."),
				"max_detail_level": levelProperty("The most an edge over this calendar may copy."),
			}),
			run: func(ctx context.Context, userID uuid.UUID, audit httpapi.Audit, args json.RawMessage) (any, error) {
				var in httpapi.GrantInput
				if err := decodeArgs(args, &in); err != nil {
					return nil, err
				}

				return g.CreateGrant(ctx, userID, in, audit)
			},
		},
		{
			name: "update_grant",
			description: "Change the maximum detail level of a grant this user gave. Only the owner may. " +
				"Narrowing a grant takes down the grantee's edges that copy more than the new level, " +
				"on the next scheduled pass. Rate limited like the web route.",
			write:   true,
			limited: true,
			schema: objectSchema([]string{"grant_id", "max_detail_level"}, map[string]any{
				"grant_id":         stringProperty("Id of the grant."),
				"max_detail_level": levelProperty("The new most an edge over the calendar may copy."),
			}),
			run: func(ctx context.Context, userID uuid.UUID, audit httpapi.Audit, args json.RawMessage) (any, error) {
				var in struct {
					GrantID string `json:"grant_id"`
					Level   string `json:"max_detail_level"`
				}

				if err := decodeArgs(args, &in); err != nil {
					return nil, err
				}

				return g.UpdateGrant(ctx, userID, in.GrantID, in.Level, audit)
			},
		},
	}

	return append(reads, writes...)
}

func (s *Server) listTools(who caller) map[string]any {
	listed := make([]map[string]any, 0, len(s.tools))

	for _, t := range s.tools {
		if t.write && who.token.Scope != storage.APITokenScopeWrite {
			continue
		}

		listed = append(listed, map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": t.schema,
		})
	}

	return map[string]any{"tools": listed}
}

type toolCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func (s *Server) callTool(ctx context.Context, who caller, params json.RawMessage) (any, *rpcError) {
	var call toolCall
	if err := json.Unmarshal(params, &call); err != nil || call.Name == "" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "a tool call needs a name"}
	}

	var picked *tool

	for i := range s.tools {
		if s.tools[i].name == call.Name {
			picked = &s.tools[i]
		}
	}

	if picked == nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool"}
	}

	if picked.write && who.token.Scope != storage.APITokenScopeWrite {
		return toolFailure(api.PermissionDenied("this token may only read, mint one with the scope write")), nil
	}

	// The budget is per user. A refused call changes nothing.
	if picked.limited {
		if allowed, retry := s.grants.Take(who.token.UserID.String()); !allowed {
			return toolFailure(api.TooManyRequests(retry)), nil
		}
	}

	audit := func(ctx context.Context, action storage.MCPAuditAction, subject uuid.UUID) error {
		_, err := s.store.MCPAudit().Record(ctx, storage.MCPAuditEntry{
			UserID:    who.token.UserID,
			TokenID:   who.token.ID,
			Action:    action,
			SubjectID: subject,
		})

		return err
	}

	result, err := picked.run(ctx, who.token.UserID, audit, call.Arguments)
	if err != nil {
		status, _, _ := httpapi.Refusal(err)
		if status >= 500 {
			// The cause is for the log. The client gets Refusal's answer.
			s.logger.ErrorContext(ctx, "a tool call failed", "tool", call.Name, "error", err)
		}

		return toolFailure(err), nil
	}

	text, err := json.Marshal(result)
	if err != nil {
		s.logger.ErrorContext(ctx, "encode a tool result", "tool", call.Name, "error", err)

		return toolFailure(err), nil
	}

	return toolText(string(text), false), nil
}

// toolFailure answers a failed call as a tool result with isError set, the
// shape the protocol gives a failure the model can read and act on. The
// body is Refusal's status, code and message and nothing else, so a missing
// row and a row of someone else are the same bytes.
func toolFailure(err error) map[string]any {
	status, code, message := httpapi.Refusal(err)

	body, _ := json.Marshal(struct {
		Status  int    `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}{status, code, message})

	return toolText(string(body), true)
}

func toolText(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}
