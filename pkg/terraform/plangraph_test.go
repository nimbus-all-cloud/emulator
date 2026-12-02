package terraform

import (
	"strings"
	"testing"
)

func TestParsePlanGraph(t *testing.T) {
	planJSON := []byte(`{
		"format_version": "1.2",
		"terraform_version": "1.5.0",
		"planned_values": {
			"root_module": {
				"resources": [
					{
						"address": "aws_vpc.main",
						"mode": "managed",
						"type": "aws_vpc",
						"name": "main",
						"values": {
							"cidr_block": "10.0.0.0/16"
						}
					},
					{
						"address": "aws_subnet.web",
						"mode": "managed",
						"type": "aws_subnet",
						"name": "web",
						"values": {
							"cidr_block": "10.0.1.0/24",
							"vpc_id": "main"
						}
					}
				],
				"child_modules": [
					{
						"address": "module.db",
						"resources": [
							{
								"address": "module.db.aws_security_group.db_sg",
								"mode": "managed",
								"type": "aws_security_group",
								"name": "db_sg",
								"values": {
									"name": "db-sg"
								}
							}
						]
					}
				]
			}
		},
		"resource_changes": [
			{
				"address": "aws_vpc.main",
				"mode": "managed",
				"type": "aws_vpc",
				"name": "main",
				"change": {
					"actions": ["create"],
					"after": { "cidr_block": "10.0.0.0/16" }
				}
			},
			{
				"address": "aws_subnet.web",
				"mode": "managed",
				"type": "aws_subnet",
				"name": "web",
				"change": {
					"actions": ["create"],
					"after": { "cidr_block": "10.0.1.0/24", "vpc_id": "main" }
				}
			},
			{
				"address": "module.db.aws_security_group.db_sg",
				"mode": "managed",
				"type": "aws_security_group",
				"name": "db_sg",
				"change": {
					"actions": ["create"],
					"after": { "name": "db-sg" }
				}
			}
		],
		"configuration": {
			"root_module": {
				"resources": [
					{
						"address": "aws_subnet.web",
						"mode": "managed",
						"type": "aws_subnet",
						"name": "web",
						"expressions": {
							"vpc_id": {
								"references": ["aws_vpc.main.id"]
							}
						}
					}
				],
				"child_modules": [
					{
						"address": "module.db",
						"resources": [
							{
								"address": "module.db.aws_security_group.db_sg",
								"mode": "managed",
								"type": "aws_security_group",
								"name": "db_sg",
								"expressions": {
									"vpc_id": {
										"references": ["aws_vpc.main.id"]
									}
								}
							}
						]
					}
				]
			}
		}
	}`)

	graph, err := ParsePlanGraph(planJSON)
	if err != nil {
		t.Fatalf("ParsePlanGraph failed: %v", err)
	}

	if graph.Summary.Total != 3 {
		t.Errorf("expected 3 total nodes, got %d", graph.Summary.Total)
	}
	if graph.Summary.Create != 3 {
		t.Errorf("expected 3 create actions, got %d", graph.Summary.Create)
	}

	// Verify edges
	if len(graph.Edges) < 2 {
		t.Errorf("expected at least 2 edges, got %d", len(graph.Edges))
	}

	foundSubnetToVpc := false
	foundSgToVpc := false
	for _, edge := range graph.Edges {
		if edge.From == "aws_subnet.web" && edge.To == "aws_vpc.main" {
			foundSubnetToVpc = true
		}
		if edge.From == "module.db.aws_security_group.db_sg" && edge.To == "aws_vpc.main" {
			foundSgToVpc = true
		}
	}

	if !foundSubnetToVpc {
		t.Error("missing edge from aws_subnet.web to aws_vpc.main")
	}
	if !foundSgToVpc {
		t.Error("missing edge from module.db.aws_security_group.db_sg to aws_vpc.main")
	}

	// Verify nodes
	for _, node := range graph.Nodes {
		if node.Provider != "aws" {
			t.Errorf("expected provider aws for %s, got %s", node.Address, node.Provider)
		}
		if node.Action != "create" {
			t.Errorf("expected action create for %s, got %s", node.Address, node.Action)
		}
	}
}

func TestParsePlanGraphNestedReferencesAndArrayValues(t *testing.T) {
	planJSON := []byte(`{
		"format_version": "1.2",
		"terraform_version": "1.6.0",
		"planned_values": {
			"root_module": {
				"resources": [
					{
						"address": "aws_vpc.zerg",
						"type": "aws_vpc",
						"name": "zerg",
						"values": {"cidr_block": "10.0.0.0/16"}
					},
					{
						"address": "aws_subnet.public_1",
						"type": "aws_subnet",
						"name": "public_1",
						"values": {"vpc_id": "aws_vpc.zerg", "availability_zone": "us-east-1a"}
					},
					{
						"address": "aws_autoscaling_group.asg",
						"type": "aws_autoscaling_group",
						"name": "asg",
						"values": {"vpc_zone_identifier": ["aws_subnet.public_1"]}
					}
				]
			}
		},
		"configuration": {
			"root_module": {
				"resources": [
					{
						"address": "aws_autoscaling_group.asg",
						"type": "aws_autoscaling_group",
						"name": "asg",
						"expressions": {
							"vpc_zone_identifier": [
								{"references": ["aws_subnet.public_1.id"]}
							]
						}
					}
				]
			}
		}
	}`)

	graph, err := ParsePlanGraph(planJSON)
	if err != nil {
		t.Fatalf("ParsePlanGraph failed: %v", err)
	}

	if graph.Summary.Total != 3 {
		t.Errorf("expected 3 nodes, got %d", graph.Summary.Total)
	}

	// Check edges: subnet -> vpc, asg -> subnet
	foundSubnetToVpc := false
	foundAsgToSubnet := false
	for _, edge := range graph.Edges {
		if edge.From == "aws_subnet.public_1" && edge.To == "aws_vpc.zerg" {
			foundSubnetToVpc = true
		}
		if edge.From == "aws_autoscaling_group.asg" && edge.To == "aws_subnet.public_1" {
			foundAsgToSubnet = true
		}
	}

	if !foundSubnetToVpc {
		t.Error("missing edge aws_subnet.public_1 -> aws_vpc.zerg")
	}
	if !foundAsgToSubnet {
		t.Error("missing edge aws_autoscaling_group.asg -> aws_subnet.public_1")
	}
}

func TestParsePlanGraphInvalidJSON(t *testing.T) {
	_, err := ParsePlanGraph([]byte("not-json"))
	if err == nil || !strings.Contains(err.Error(), "invalid plan JSON") {
		t.Fatalf("expected error on invalid json, got %v", err)
	}
}
