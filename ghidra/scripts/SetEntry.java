// SetEntry.java - register a program entry point + function before analysis.
// Usage: analyzeHeadless ... -preScript SetEntry.java <addr>
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.symbol.SymbolTable;

public class SetEntry extends GhidraScript {
    public void run() throws Exception {
        long e = Long.decode(getScriptArgs()[0]);
        Address a = currentProgram.getAddressFactory().getDefaultAddressSpace().getAddress(e);
        try { createFunction(a, "entry"); } catch (Exception ex) { /* already exists */ }
        currentProgram.getSymbolTable().addExternalEntryPoint(a);
        println("entry registered at " + a);
    }
}