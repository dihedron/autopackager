.PHONY: help
help: ## show this help message for all targets
	@awk 'BEGIN {FS = ":.*##"; printf "\nusage:\n  make \033[36m\033[0m<target>\nwhere target is one of:\n"} /^[$$()% a-zA-Z_-]+:.*?##/ { printf "    \033[36m%-45s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
